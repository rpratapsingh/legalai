import { agents, ApiError, type ProposedDraft, type ProposedReview, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { Button, Eyebrow, ErrorNote } from "./ui";

/** Something the agent suggests in a thread. It exists only once a lawyer clicks. */
function Card({
  kind,
  id,
  name,
  title,
  children,
  look,
  make,
  list,
  action,
  note,
  open,
  edit,
}: {
  kind: string;
  id: string;
  name: string;
  title: string;
  children: ReactNode;
  look: () => Promise<unknown>;
  make: () => Promise<unknown>;
  list: string[];
  action: string;
  note: string;
  open: ReactNode;
  edit: boolean;
}) {
  const cache = useQueryClient();
  const key = [kind, id, "made"];
  const made = useQuery<boolean>({
    queryKey: key,
    retry: false,
    queryFn: async () => {
      try {
        await look();
        return true;
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return false;
        throw e;
      }
    },
  });
  const create = useMutation({
    mutationFn: make,
    onSuccess: async () => {
      cache.setQueryData(key, true);
      await cache.invalidateQueries({ queryKey: list });
    },
  });
  return (
    <section aria-label={`Proposed ${name}`} className="my-3 rounded border border-line p-4">
      <Eyebrow>{made.data ? name : `Proposed ${name}`}</Eyebrow>
      <p className="mt-1 mb-0 font-medium">{title}</p>
      <p className="m-0 mt-1 text-[13px] text-soft">{children}</p>
      {(made.error ?? create.error) && <ErrorNote error={made.error ?? create.error} />}
      <div className="mt-3 flex flex-wrap items-center gap-3 text-[13px]">
        {made.data
          ? open
          : edit &&
            made.data === false && (
              <>
                <Button disabled={create.isPending} onClick={() => create.mutate()}>
                  {action}
                </Button>
                <span className="text-soft">{note}</span>
              </>
            )}
      </div>
    </section>
  );
}

export function ProposedDraftCard({
  matterId,
  draft: d,
  canEdit,
}: {
  matterId: string;
  draft: ProposedDraft;
  canEdit: boolean;
}) {
  return (
    <Card
      kind="draft"
      id={d.id}
      name="draft"
      title={d.title}
      edit={canEdit}
      list={["drafts", matterId]}
      action="Make this draft"
      note="You see the outline first. Nothing is written until you say so."
      look={() => read(agents.GET("/v1/drafts/{draftId}", { params: { path: { draftId: d.id } } }))}
      make={() =>
        read(
          agents.POST("/v1/matters/{matterId}/drafts", {
            params: { path: { matterId } },
            body: {
              id: d.id,
              title: d.title,
              templateId: d.templateId,
              ...(d.files.length ? { fileIds: d.files.map((f) => f.id) } : {}),
            },
          }),
        )
      }
      open={
        <Link
          to="/matters/$matterId/drafts/$draftId"
          params={{ matterId, draftId: d.id }}
          className="font-medium text-ink"
        >
          Open the draft
        </Link>
      }
    >
      From {d.template}. Draws on {d.files.length ? d.files.map((f) => f.name).join(", ") : "every file in the matter"}.
    </Card>
  );
}

export function ProposedReviewCard({
  matterId,
  review: r,
  canEdit,
}: {
  matterId: string;
  review: ProposedReview;
  canEdit: boolean;
}) {
  return (
    <Card
      kind="contract"
      id={r.id}
      name="contract review"
      title={r.file.name}
      edit={canEdit}
      list={["contracts", matterId]}
      action="Start this review"
      note="The contract itself is not changed."
      look={() => read(agents.GET("/v1/contract-reviews/{reviewId}", { params: { path: { reviewId: r.id } } }))}
      make={() =>
        read(
          agents.POST("/v1/matters/{matterId}/contract-reviews", {
            params: { path: { matterId } },
            body: { id: r.id, fileId: r.file.id, playbookId: r.playbookId },
          }),
        )
      }
      open={
        <Link
          to="/matters/$matterId/contract-reviews/$reviewId"
          params={{ matterId, reviewId: r.id }}
          className="font-medium text-ink"
        >
          Open the review
        </Link>
      }
    >
      Held against {r.playbook}.
    </Card>
  );
}
