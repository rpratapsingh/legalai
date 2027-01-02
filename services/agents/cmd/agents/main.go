// Command agents runs long tasks. `agents api` and `agents work` run one half
// each, so they can scale apart; `agents` runs both.
// `agents migrate` updates its tables; run it after `core migrate`.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/api"
	"legalai.local/legalai/services/agents/internal/brief"
	"legalai.local/legalai/services/agents/internal/contracts"
	"legalai.local/legalai/services/agents/internal/drafts"
	"legalai.local/legalai/services/agents/internal/erasing"
	"legalai.local/legalai/services/agents/internal/facts"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/internal/problems"
	"legalai.local/legalai/services/agents/internal/relations"
	"legalai.local/legalai/services/agents/internal/runs"
	"legalai.local/legalai/services/agents/internal/tables"
	"legalai.local/legalai/services/agents/internal/tasks"
	"legalai.local/legalai/services/agents/migrations"
)

func main() {
	defer telemetry.Start(context.Background(), "agents")()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	what := "both"
	if len(os.Args) > 1 {
		what = os.Args[1]
	}
	var err error
	switch what {
	case "migrate":
		err = migrate(ctx)
	case "both", "api", "work":
		err = serve(ctx, what != "work", what != "api")
	default:
		err = errors.New("choose api, work or migrate")
	}
	if err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func migrate(ctx context.Context) error {
	db, err := sql.Open("pgx", os.Getenv("DB_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("agents.migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

type starter struct{ client.Client }

func (s starter) Start(ctx context.Context, run uuid.UUID) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "run-" + run.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING}, runs.WorkflowName, run.String())
	return err
}

func (s starter) Decide(ctx context.Context, run uuid.UUID, choice string) error {
	return s.SignalWorkflow(ctx, "run-"+run.String(), "", runs.Decide, choice)
}

func (s starter) StartTask(ctx context.Context, task uuid.UUID, parallel int, planFirst bool) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "task-" + task.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: tasks.Longest}, tasks.WorkflowName, task.String(), parallel, planFirst)
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil // the same request again
	}
	return err
}

func (s starter) AskPart(ctx context.Context, version uuid.UUID) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "part-talk-" + version.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: 24 * time.Hour}, tasks.TalkName, version.String())
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil
	}
	return err
}

func (s starter) FillTable(ctx context.Context, fill uuid.UUID, parallel int) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "table-" + fill.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: tables.Longest}, tables.WorkflowName, fill.String(), parallel)
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil
	}
	return err
}

func (s starter) StopTable(ctx context.Context, fill uuid.UUID) error {
	err := s.SignalWorkflow(ctx, "table-"+fill.String(), "", tables.Signal, "stop")
	var gone *serviceerror.NotFound
	if errors.As(err, &gone) {
		return nil // it has just finished
	}
	return err
}

func (s starter) FindProblems(ctx context.Context, run uuid.UUID, parallel int) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "problems-" + run.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: problems.Longest}, problems.WorkflowName, run.String(), parallel)
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil
	}
	return err
}

func (s starter) StopProblems(ctx context.Context, run uuid.UUID) error {
	err := s.SignalWorkflow(ctx, "problems-"+run.String(), "", problems.Signal, "stop")
	var gone *serviceerror.NotFound
	if errors.As(err, &gone) {
		return nil // it has just finished
	}
	return err
}

func (s starter) FindRelations(ctx context.Context, run uuid.UUID, parallel int) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "relations-" + run.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: relations.Longest}, relations.WorkflowName, run.String(), parallel)
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil
	}
	return err
}

func (s starter) StopRelations(ctx context.Context, run uuid.UUID) error {
	err := s.SignalWorkflow(ctx, "relations-"+run.String(), "", relations.Signal, "stop")
	var gone *serviceerror.NotFound
	if errors.As(err, &gone) {
		return nil // it has just finished
	}
	return err
}

func (s starter) WriteDraft(ctx context.Context, run uuid.UUID, parallel int) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "draft-" + run.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: drafts.Longest}, drafts.WorkflowName, run.String(), parallel)
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil
	}
	return err
}

func (s starter) StopDraft(ctx context.Context, run uuid.UUID) error {
	err := s.SignalWorkflow(ctx, "draft-"+run.String(), "", drafts.Signal, "stop")
	var gone *serviceerror.NotFound
	if errors.As(err, &gone) {
		return nil // it has just finished
	}
	return err
}

func (s starter) ReviewContract(ctx context.Context, run uuid.UUID, parallel int) error {
	_, err := s.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "contract-" + run.String(), TaskQueue: runs.Queue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionTimeout: contracts.Longest}, contracts.WorkflowName, run.String(), parallel)
	var already *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &already) {
		return nil
	}
	return err
}

func (s starter) StopContract(ctx context.Context, run uuid.UUID) error {
	err := s.SignalWorkflow(ctx, "contract-"+run.String(), "", contracts.Signal, "stop")
	var gone *serviceerror.NotFound
	if errors.As(err, &gone) {
		return nil // it has just finished
	}
	return err
}

// Brief goes over the matter as soon as no file is still being read.
func (s starter) Brief(ctx context.Context, matter, work uuid.UUID) error {
	_, err := s.SignalWithStartWorkflow(ctx, "brief-"+matter.String(), brief.Now, work.String(), client.StartWorkflowOptions{
		TaskQueue: runs.Queue, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
	}, brief.WorkflowName, matter.String(), 0)
	return err
}

func (s starter) Tell(ctx context.Context, task uuid.UUID, what string) error {
	return s.SignalWorkflow(ctx, "task-"+task.String(), "", tasks.Signal, what)
}

func serve(ctx context.Context, web, work bool) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is missing; get it from `core public-key`")
	}
	known, err := recipes.Load()
	if err != nil {
		return err
	}
	agents, err := recipes.LoadAgents()
	if err != nil {
		return err
	}
	if err := tasks.Check(agents); err != nil {
		return err
	}
	table, err := recipes.LoadTable()
	if err != nil {
		return err
	}
	draft, err := recipes.LoadDraft()
	if err != nil {
		return err
	}
	contract, err := recipes.LoadContract()
	if err != nil {
		return err
	}
	problemRecipe, err := recipes.LoadProblems()
	if err != nil {
		return err
	}
	relationRecipe, err := recipes.LoadRelations()
	if err != nil {
		return err
	}
	briefRecipe, err := recipes.LoadBrief()
	if err != nil {
		return err
	}
	if _, ok := known["chronology"]; !ok {
		return errors.New("the chronology recipe is missing")
	}
	db, err := firmdb.Open(ctx, os.Getenv("AGENTS_DB_WRITE_URL"), os.Getenv("AGENTS_DB_READ_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	links := map[string]*grpc.ClientConn{}
	for _, name := range []string{"CORE_GRPC_ADDR", "SEARCH_ADDR", "MODELGW_ADDR", "CORPUS_ADDR", "RESEARCH_GRPC_ADDR"} {
		options := []grpc.DialOption{grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(16 << 20))}
		if name == "MODELGW_ADDR" {
			options = append(options, usage.Dial()...)
		}
		if name == "SEARCH_ADDR" {
			options = append(options, usage.DialWork()...) // search's own model calls keep the work's name
		}
		c, err := rpc.Dial(os.Getenv(name), options...)
		if err != nil {
			return err
		}
		defer c.Close()
		links[name] = c
	}
	core, law, threads := corepb.NewMatterServiceClient(links["CORE_GRPC_ADDR"]), cpb.NewCorpusServiceClient(links["CORPUS_ADDR"]), rpb.NewThreadServiceClient(links["RESEARCH_GRPC_ADDR"])
	jobs, err := temporalx.Connect(ctx, os.Getenv("TEMPORAL_ADDR"))
	if err != nil {
		return err
	}
	defer jobs.Close()
	if work {
		w := worker.New(jobs, runs.Queue, worker.Options{MaxConcurrentActivityExecutionSize: 8, WorkerStopTimeout: 20 * time.Second, Interceptors: []interceptor.WorkerInterceptor{&job.Counted{}, &temporalx.Measured{}}})
		w.RegisterWorkflowWithOptions(runs.RunRecipe, workflow.RegisterOptions{Name: runs.WorkflowName})
		w.RegisterWorkflowWithOptions(runs.RunPart, workflow.RegisterOptions{Name: runs.PartName})
		w.RegisterActivity(&runs.Activities{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Matters: core, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipes: known, Public: key})
		sources, _ := strconv.Atoi(os.Getenv("TASK_SOURCES"))
		w.RegisterWorkflowWithOptions(tasks.RunTask, workflow.RegisterOptions{Name: tasks.WorkflowName})
		w.RegisterWorkflowWithOptions(tasks.RunPartTalk, workflow.RegisterOptions{Name: tasks.TalkName})
		// Named apart from the recipe steps, because both have a Finish and a Plan.
		w.RegisterActivityWithOptions(&tasks.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Matters: core, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Law: law, Threads: threads, Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipes: agents, Table: table, Draft: draft, Library: corepb.NewLibraryServiceClient(links["CORE_GRPC_ADDR"]), Preferences: corepb.NewPreferenceServiceClient(links["CORE_GRPC_ADDR"]), Outside: corepb.NewOutsideServiceClient(links["CORE_GRPC_ADDR"]), Sources: sources}, activity.RegisterOptions{Name: tasks.Prefix})
		w.RegisterWorkflowWithOptions(tables.FillTable, workflow.RegisterOptions{Name: tables.WorkflowName})
		w.RegisterActivityWithOptions(&tables.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipe: table, Batch: sources}, activity.RegisterOptions{Name: tables.Prefix})
		w.RegisterWorkflowWithOptions(drafts.WriteDraft, workflow.RegisterOptions{Name: drafts.WorkflowName})
		w.RegisterActivityWithOptions(&drafts.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Law: law, Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipe: draft, Sources: sources}, activity.RegisterOptions{Name: drafts.Prefix})
		w.RegisterWorkflowWithOptions(contracts.ReviewContract, workflow.RegisterOptions{Name: contracts.WorkflowName})
		w.RegisterActivityWithOptions(&contracts.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipe: contract, Batch: sources}, activity.RegisterOptions{Name: contracts.Prefix})
		w.RegisterWorkflowWithOptions(problems.FindProblems, workflow.RegisterOptions{Name: problems.WorkflowName})
		w.RegisterActivityWithOptions(&problems.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Matters: core, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipe: problemRecipe, Batch: sources}, activity.RegisterOptions{Name: problems.Prefix})
		w.RegisterWorkflowWithOptions(relations.FindRelations, workflow.RegisterOptions{Name: relations.WorkflowName})
		w.RegisterActivityWithOptions(&relations.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Matters: core, Readings: corepb.NewActivityServiceClient(links["CORE_GRPC_ADDR"]), Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipe: relationRecipe, Batch: sources}, activity.RegisterOptions{Name: relations.Prefix})
		w.RegisterWorkflowWithOptions(brief.BriefMatter, workflow.RegisterOptions{Name: brief.WorkflowName})
		w.RegisterActivityWithOptions(&brief.Activities{Base: job.Base{DB: db, Work: corepb.NewWorkServiceClient(links["CORE_GRPC_ADDR"]), Public: key}, Matters: core, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]),
			Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Recipe: briefRecipe, Chronology: known["chronology"], Problems: problemRecipe, Relations: relationRecipe}, activity.RegisterOptions{Name: brief.Prefix})
		w.RegisterActivityWithOptions((&erasing.Eraser{DB: db, Files: spb.NewSearchEraseServiceClient(links["SEARCH_ADDR"]), Threads: rpb.NewThreadEraseServiceClient(links["RESEARCH_GRPC_ADDR"]), Records: mpb.NewRecordEraseServiceClient(links["MODELGW_ADDR"])}).EraseWork, activity.RegisterOptions{Name: erasing.Name})
		if err := w.Start(); err != nil {
			return err
		}
		defer w.Stop()
	}
	errs := make(chan error, 2)
	if web {
		// For the research service only. No route from outside leads here.
		l, err := net.Listen("tcp", os.Getenv("AGENTS_GRPC_ADDR"))
		if err != nil {
			return err
		}
		door := rpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(key)))
		apb.RegisterFactServiceServer(door, &facts.Server{DB: db})
		apb.RegisterRelationServiceServer(door, &relations.Server{DB: db, Matters: core})
		defer door.GracefulStop()
		go func() { errs <- door.Serve(l) }()
		s := &http.Server{Addr: os.Getenv("AGENTS_ADDR"), Handler: api.New(api.Needs{DB: db, Core: core, Threads: threads, Law: law, Files: spb.NewSearchServiceClient(links["SEARCH_ADDR"]), Jobs: starter{jobs}, Recipes: known, Agents: agents, Table: table, Problems: problemRecipe, Relations: relationRecipe, Models: mpb.NewModelGatewayServiceClient(links["MODELGW_ADDR"]), Records: mpb.NewRecordServiceClient(links["MODELGW_ADDR"]), Draft: draft, Contract: contract, Library: corepb.NewLibraryServiceClient(links["CORE_GRPC_ADDR"]), Decisions: corepb.NewDecisionServiceClient(links["CORE_GRPC_ADDR"]), Preferences: corepb.NewPreferenceServiceClient(links["CORE_GRPC_ADDR"]), Key: key}), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
		go func() { errs <- s.ListenAndServe() }()
		defer func() {
			bye, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = s.Shutdown(bye)
		}()
	}
	health.Ready(ctx)
	slog.Info("ready", "recipes", len(known))
	select {
	case err = <-errs:
		return err
	case <-ctx.Done():
		return nil
	}
}
