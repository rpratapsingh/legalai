// Shared by the web app and the add-ins. Types come from contracts/openapi.
import createClient from "openapi-fetch";
import type { components as Agents, paths as AgentsPaths } from "./agents.gen";
import type { components as Corpus, paths as CorpusPaths } from "./corpus.gen";
import type { components as Core, paths as CorePaths } from "./core.gen";
import type { components as Research, paths as ResearchPaths } from "./research.gen";

export type Me = Core["schemas"]["Me"];
export type PreferenceList = Core["schemas"]["PreferenceList"];
export type FirmSkill = Core["schemas"]["FirmSkill"];
export type OutsideSearches = Core["schemas"]["OutsideSearches"];
export type MicrosoftState = Core["schemas"]["MicrosoftState"];
export type MicrosoftCode = Core["schemas"]["MicrosoftCode"];
export type MicrosoftEnd = Core["schemas"]["MicrosoftEnd"];
export type LinkContents = Core["schemas"]["LinkContents"];
export type LinkProblem = Core["schemas"]["LinkProblem"];
export type OutsideLog = Core["schemas"]["OutsideLog"];
export type CourtRecord = Core["schemas"]["CourtRecord"];
export type Skill = Core["schemas"]["Skill"];
export type SkillList = Core["schemas"]["SkillList"];
export type SkillWords = Core["schemas"]["SkillWords"];
export type WordFormat = Core["schemas"]["WordFormat"];
export type ReviewRuleList = Core["schemas"]["ReviewRuleList"];
export type Client = Core["schemas"]["Client"];
export type Matter = Core["schemas"]["Matter"];
export type NewMatter = Core["schemas"]["NewMatter"];
export type MatterDetails = Core["schemas"]["MatterDetails"];
export type Kind = Core["schemas"]["Kind"];
export type MatterFile = Core["schemas"]["MatterFile"];
export type UnsureReading = Core["schemas"]["UnsureReading"];
export type ReadingList = Core["schemas"]["ReadingList"];
export type PersonInfo = Core["schemas"]["PersonInfo"];
export type Group = Core["schemas"]["Group"];
export type Access = Core["schemas"]["Access"];
export type Deletion = Core["schemas"]["Deletion"];
export type DeletionList = Core["schemas"]["DeletionList"];
export type DeletionRecord = Core["schemas"]["DeletionRecord"];
export type LegalHold = Core["schemas"]["LegalHold"];
export type TrashedFile = Core["schemas"]["TrashedFile"];
export type TrashedMatter = Core["schemas"]["TrashedMatter"];
export type SignIn = Core["schemas"]["SignIn"];
export type NewSyncKey = Core["schemas"]["NewSyncKey"];
export type Usage = Core["schemas"]["Usage"];
export type UsageLine = Core["schemas"]["UsageLine"];
export type UsageMore = Core["schemas"]["UsageMore"];
export type LibraryItem = Core["schemas"]["LibraryItem"];
export type LibraryKind = Core["schemas"]["LibraryKind"];
export type LibraryLine = Core["schemas"]["LibraryLine"];
export type LibraryRule = Core["schemas"]["LibraryRule"];
export type LibrarySection = Core["schemas"]["LibrarySection"];
export type LibraryVersion = Core["schemas"]["LibraryVersion"];
export type NewLibraryItem = Core["schemas"]["NewLibraryItem"];
export type Activity = Core["schemas"]["Activity"];
export type ActivityKind = Core["schemas"]["ActivityKind"];
export type EthicalWall = Core["schemas"]["EthicalWall"];
export type EthicalWallTarget = Core["schemas"]["EthicalWallTarget"];
export type Orphan = Core["schemas"]["Orphan"];
export type Role = Core["schemas"]["Role"];
export type Folder = Core["schemas"]["Folder"];
export type Found = Core["schemas"]["Found"];
export type FileHit = Core["schemas"]["FileHit"];
export type FileHits = Core["schemas"]["FileHits"];
export type LookIn = NonNullable<Research["schemas"]["NewQuestion"]["lookIn"]>;
export type ActSection = Research["schemas"]["ActSection"];
export type SectionNotes = Research["schemas"]["SectionNotes"];
export type ThreadSummary = Research["schemas"]["ThreadSummary"];
export type ListedThread = Research["schemas"]["ListedThread"];
export type Thread = Research["schemas"]["Thread"];
export type Question = Research["schemas"]["Question"];
export type Paragraph = Research["schemas"]["Paragraph"];
export type AnswerTable = Research["schemas"]["AnswerTable"];
export type Calculation = Research["schemas"]["Calculation"];
export type Confidence = Research["schemas"]["Confidence"];
export type Source = Research["schemas"]["Source"];
export type LaterSummary = Research["schemas"]["LaterSummary"];
export type LaterTreatment = Research["schemas"]["LaterTreatment"];
export type LaterKind = Research["schemas"]["LaterKind"];
export type Judgment = Research["schemas"]["Judgment"];
export type Ending = Research["schemas"]["Ending"];
export type ChronologyRun = Agents["schemas"]["ChronologyRun"];
export type Task = Agents["schemas"]["Task"];
export type TaskEvent = Agents["schemas"]["TaskEvent"];
export type TaskEnding = Agents["schemas"]["TaskEnding"];
export type TaskStep = Agents["schemas"]["TaskStep"];
export type TaskPart = Agents["schemas"]["TaskPart"];
export type TaskKind = Agents["schemas"]["TaskKind"];
export type ProposedPlan = Agents["schemas"]["ProposedPlan"];
export type PlanDecision = Agents["schemas"]["PlanDecision"];
export type PlannedSearch = Agents["schemas"]["PlannedSearch"];
export type OutsideSearch = Agents["schemas"]["OutsideSearch"];
export type Counterpoint = Agents["schemas"]["Counterpoint"];
export type SecondReading = Agents["schemas"]["SecondReading"];
export type PartDetail = Agents["schemas"]["PartDetail"];
export type PartVersion = Agents["schemas"]["PartVersion"];
export type WorkItem = Agents["schemas"]["WorkItem"];
export type StepDetail = Agents["schemas"]["StepDetail"];
export type News = Agents["schemas"]["News"];
export type WaitingList = Agents["schemas"]["WaitingList"];
export type ChronologyRunDetail = Agents["schemas"]["ChronologyRunDetail"];
export type FoundDate = Agents["schemas"]["FoundDate"];
export type DateList = Agents["schemas"]["DateList"];
export type TimeLimit = Agents["schemas"]["TimeLimit"];
export type DateCheck = Agents["schemas"]["DateCheck"];
export type Draft = Agents["schemas"]["Draft"];
export type DraftParagraph = Agents["schemas"]["DraftParagraph"];
export type DraftParagraphHistory = Agents["schemas"]["DraftParagraphHistory"];
export type DraftSection = Agents["schemas"]["DraftSection"];
export type DraftSource = Agents["schemas"]["DraftSource"];
export type DraftSummary = Agents["schemas"]["DraftSummary"];
export type SectionVersions = Agents["schemas"]["SectionVersions"];
export type ContractCopy = Agents["schemas"]["ContractCopy"];
export type ContractForWord = Agents["schemas"]["ContractForWord"];
export type EditForWord = Agents["schemas"]["EditForWord"];
export type ContractReview = Agents["schemas"]["ContractReview"];
export type ContractReviewSummary = Agents["schemas"]["ContractReviewSummary"];
export type ContractRule = Agents["schemas"]["ContractRule"];
export type TableSummary = Agents["schemas"]["TableSummary"];
export type TableSuggestions = Agents["schemas"]["TableSuggestions"];
export type ColumnQuestion = Agents["schemas"]["ColumnQuestion"];
export type ReviewTable = Agents["schemas"]["Table"];
export type ProposedDraft = Agents["schemas"]["ProposedDraft"];
export type WrittenBlock = Agents["schemas"]["WrittenBlock"];
export type WrittenBlockEdit = Agents["schemas"]["WrittenBlockEdit"];
export type WrittenDocument = Agents["schemas"]["WrittenDocument"];
export type WrittenDocumentSummary = Agents["schemas"]["WrittenDocumentSummary"];
export type WrittenRun = Agents["schemas"]["WrittenRun"];
export type WrittenVersion = Agents["schemas"]["WrittenVersion"];
export type ProposedReview = Agents["schemas"]["ProposedReview"];
export type ProposedTable = Agents["schemas"]["ProposedTable"];
export type Problem = Agents["schemas"]["Problem"];
export type AddedDate = Agents["schemas"]["AddedDate"];
export type Topic = Agents["schemas"]["Topic"];
export type Brief = Agents["schemas"]["Brief"];
export type BriefParagraph = Agents["schemas"]["BriefParagraph"];
export type Deadline = Agents["schemas"]["Deadline"];
export type MatterForm = Agents["schemas"]["MatterForm"];
export type Paper = Agents["schemas"]["Paper"];
export type FileRelation = Agents["schemas"]["FileRelation"];
export type FileRelationList = Agents["schemas"]["FileRelationList"];
export type RelationKind = Agents["schemas"]["RelationKind"];
export type RelationRun = Agents["schemas"]["RelationRun"];
export type PaperList = Agents["schemas"]["PaperList"];
export type ProblemList = Agents["schemas"]["ProblemList"];
export type FactList = Agents["schemas"]["FactList"];
export type Fact = Agents["schemas"]["Fact"];
export type FactAnswer = Agents["schemas"]["FactAnswer"];
export type Settled = Agents["schemas"]["Settled"];
export type TableCell = Agents["schemas"]["Cell"];
export type CellDetail = Agents["schemas"]["CellDetail"];
export type Review = Agents["schemas"]["Review"];
export type PassageView = Research["schemas"]["PassageView"];
export type ClearerQuestion = Research["schemas"]["ClearerQuestion"];
export type Length = Research["schemas"]["Length"];
export type TechnicalQuestions = Research["schemas"]["TechnicalQuestions"];
export type TechnicalQuestion = Research["schemas"]["TechnicalQuestion"];
export type TechnicalModels = Research["schemas"]["TechnicalModels"];
export type TechnicalTasks = Agents["schemas"]["TechnicalTasks"];
export type TechnicalTask = Agents["schemas"]["TechnicalTask"];
export type WorkStage = Research["schemas"]["WorkStage"];
export type ModelCall = Research["schemas"]["ModelCall"];
export type ModelCallList = Research["schemas"]["ModelCallList"];
export type ModelCallSummary = Research["schemas"]["ModelCallSummary"];

export type ReviewQueue = Corpus["schemas"]["Queue"];
export type ReviewItem = Corpus["schemas"]["Item"];
export type ReviewDetail = Corpus["schemas"]["ItemDetail"];
export type ReviewState = Corpus["schemas"]["State"];
export type CodeQueue = Corpus["schemas"]["CodeQueue"];
export type CodeItem = Corpus["schemas"]["CodeItem"];
export type ReviewDecision = Corpus["schemas"]["Decision"];

export class ApiError extends Error {
  /** reference is the request's ID in every service's log, for support to find it. */
  constructor(
    readonly status: number,
    readonly reference = "",
  ) {
    super(`request failed (${status})`);
  }
}

/** The ID the services gave this request, or "" when there is none. */
export const referenceOf = (r: Response) =>
  /^[0-9a-f]{32}$/.test(r.headers.get("X-Reference") ?? "") ? r.headers.get("X-Reference")! : "";

const origin = globalThis.location?.origin ?? "";
let key: string | undefined;
/** The Word add-in sends a key of its own, because Word may hold cookies back. */
export const sendKey = (k: string | undefined) => {
  key = k;
};
function send(r: Request): Promise<Response> {
  if (!key) return globalThis.fetch(r);
  const mine = new Request(r, { credentials: "omit" });
  mine.headers.set("Authorization", `Bearer ${key}`);
  return globalThis.fetch(mine);
}

export const core = createClient<CorePaths>({ baseUrl: `${origin}/api/core`, fetch: send });
export const research = createClient<ResearchPaths>({ baseUrl: `${origin}/api/research`, fetch: send });

export const agents = createClient<AgentsPaths>({ baseUrl: `${origin}/api/agents`, fetch: send });

/** The law review, which only our own lawyers can open. */
export const corpus = createClient<CorpusPaths>({ baseUrl: `${origin}/api/corpus`, fetch: send });

/** Returns the data, or throws an ApiError carrying only the status. */
export async function read<T>(call: Promise<{ data?: T; response: Response }>): Promise<T> {
  const { data, response } = await call;
  if (!response.ok) throw new ApiError(response.status, referenceOf(response));
  return data as T;
}
