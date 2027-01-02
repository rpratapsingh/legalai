package provider

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/google/uuid"

	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/modelgw/internal/routes"
)

// Trial calls Claude directly with a developer's own key, to judge answers before
// Bedrock is ready. This line leaves India, so it refuses whatever may belong to a
// client, and it stops for good when its money is spent.
type Trial struct {
	claude Bedrock // the same request and the same reading, by another road
	models anthropic.ModelService
	purse  *purse
	since  time.Time
	wait   time.Duration // before the first new try, when Claude says that there are too many calls
}

// NewTrial reads the key and what was spent before from a folder that Git ignores.
// It makes no call.
func NewTrial(folder string, most float64, since time.Time, more ...option.RequestOption) (*Trial, error) {
	raw, err := os.ReadFile(filepath.Join(folder, "key"))
	key := strings.TrimSpace(string(raw))
	if err != nil || key == "" {
		return nil, errors.New("there is no key in " + filepath.Join(folder, "key"))
	}
	p, err := openPurse(filepath.Join(folder, "spent.json"), most)
	if err != nil {
		return nil, err
	}
	// The SDK must not try again by itself: each try could cost money that nobody held.
	all := append([]option.RequestOption{option.WithEnvironmentProduction(), option.WithAPIKey(key), option.WithMaxRetries(0)}, more...)
	return &Trial{Bedrock{anthropic.NewMessageService(all...)}, anthropic.NewModelService(all...), p, since, 5 * time.Second}, nil
}

// Ready asks whether the key works and each model still exists. Asking is free.
func (t *Trial) Ready(ctx context.Context, table *routes.Table) error {
	asked := map[string]bool{}
	for _, r := range table.Routes {
		if r.Provider != "claude-trial" || asked[r.Model] {
			continue
		}
		asked[r.Model] = true
		if _, err := t.models.Get(ctx, r.Model, anthropic.ModelGetParams{}); err != nil {
			return fmt.Errorf("%s cannot be used with this key: %w", r.Model, plain(ctx, err))
		}
	}
	return nil
}

// EvalWork is the name our scoring of public law gives its calls.
const EvalWork = "eval"

// invented says whether a call is for work that was made for the trial. A matter's ID
// holds the time it was made: one from before the trial may be a real one. A call that
// names no matter counts only when our own scoring says that it made it.
func (t *Trial) invented(ctx context.Context) bool {
	who, ok := usage.From(ctx)
	if !ok {
		return strings.HasPrefix(usage.WorkFrom(ctx), EvalWork+":")
	}
	other, err := usage.OtherFrom(ctx, who.Matter)
	return err == nil && t.fresh(who.Matter) && (other == uuid.Nil || t.fresh(other))
}

func (t *Trial) fresh(matter uuid.UUID) bool {
	if matter.Version() != 7 {
		return false
	}
	made := time.UnixMilli(int64(binary.BigEndian.Uint64(matter[:8]) >> 16)) // the first 48 bits
	return !made.Before(t.since.Truncate(time.Millisecond))
}

func (t *Trial) Generate(ctx context.Context, r routes.Route, p Prompt, emit Emit) (Usage, error) {
	if !t.invented(ctx) {
		return Usage{}, errors.New("provider: the trial takes only matters made for it")
	}
	back, err := t.purse.hold(atMost(r, p))
	if err != nil {
		return Usage{}, err
	}
	u, err := t.claude.Generate(ctx, r, p, emit)
	var free refused
	for try := 0; try < 4 && errors.As(err, &free) && free.status == 429; try++ { // a new key may make few calls a minute
		select {
		case <-ctx.Done():
		case <-time.After(t.wait << try):
			u, err = t.claude.Generate(ctx, r, p, emit)
			continue
		}
		break
	}
	switch {
	case err == nil:
		return u, back(price(r, u))
	case errors.As(err, &free) && free.status >= 400: // an error inside a reply comes with status 200
		return u, errors.Join(err, back(0))
	}
	return u, err // it broke off halfway: nobody says what it cost, so all that was held stays spent
}

func (*Trial) Embed(context.Context, routes.Route, []string) ([][]float32, int64, error) {
	return nil, 0, errors.New("provider: the trial makes no embeddings")
}

const million = 1e6

func price(r routes.Route, u Usage) float64 {
	fresh := u.Input - u.Cached - u.CacheWritten
	return (float64(fresh)*r.InputPrice + float64(u.Cached)*r.CachedPrice + float64(u.CacheWritten)*r.CacheWritePrice + float64(u.Output)*r.OutputPrice) / million
}

// atMost is what a call can cost: every token the reply may have, and a token for
// every two bytes sent, which is more than English or Hindi needs.
func atMost(r routes.Route, p Prompt) float64 {
	sent := len(p.System) + len(p.Schema)
	for _, tool := range p.Tools {
		sent += len(tool.Name) + len(tool.Description) + len(tool.Schema)
	}
	for _, m := range p.Messages {
		for _, b := range m.Blocks {
			sent += len(b.Text) + len(b.State)
			if b.Call != nil {
				sent += len(b.Call.Name) + len(b.Call.Input)
			}
			if b.Result != nil {
				sent += len(b.Result.Text)
			}
		}
	}
	return price(r, Usage{Input: int64(sent/2 + 1000), CacheWritten: int64(sent/2 + 1000), Output: int64(r.MaxOutputTokens)})
}

// purse keeps what was spent in a file, so that a restart does not begin again at zero.
type purse struct {
	mu   sync.Mutex
	path string
	most float64
	kept struct {
		Dollars float64 `json:"dollars"` // with what is held for calls that still run
		Calls   int     `json:"calls"`
	}
}

func openPurse(path string, most float64) (*purse, error) {
	p := &purse{path: path, most: most}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, p.save()
	}
	if err == nil {
		err = json.Unmarshal(raw, &p.kept)
	}
	if err != nil || p.kept.Dollars < 0 {
		return nil, errors.New("what the trial has spent cannot be read, so it does not start")
	}
	return p, nil
}

// hold sets aside what a call can cost. The function it gives back puts the true cost
// in its place. A call that could go past the limit is never made.
func (p *purse) hold(most float64) (back func(cost float64) error, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.kept.Dollars+most > p.most {
		slog.Warn("the Claude trial has no money left for this call", "spent", p.kept.Dollars, "limit", p.most)
		return nil, fmt.Errorf("provider: the trial's limit of $%.2f would be passed", p.most)
	}
	p.kept.Dollars += most
	p.kept.Calls++
	if err := p.save(); err != nil {
		return nil, err
	}
	return func(cost float64) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.kept.Dollars += cost - most
		return p.save()
	}, nil
}

func (p *purse) save() error {
	raw, err := json.Marshal(p.kept)
	if err == nil {
		err = os.WriteFile(p.path+".new", raw, 0o600)
	}
	if err == nil {
		err = os.Rename(p.path+".new", p.path)
	}
	if err != nil {
		return errors.New("provider: what the trial has spent cannot be saved")
	}
	return nil
}
