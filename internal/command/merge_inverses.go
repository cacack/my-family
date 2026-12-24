package command

// mergeInverse says how a merge revert undoes one type of replayed event
// (ADR-019 §1): the kind of record it changed, whose net effect is undone, or
// why it cannot be.
type mergeInverse struct {
	// kind is the kind of the record on the event's stream.
	kind recordKind
	// undo is the event type that undoes it when it is the merge's only change
	// to the record: the table as ADR-019 has it, not what the plan reads, which
	// is the kind's recordSpec. The net effect of several can call for another: a record
	// the merge edited and then deleted is restored, not updated.
	undo string
	// refusal is why the merge cannot be reverted, for a type nothing undoes.
	// Exactly one of undo and refusal is set.
	refusal string
}

// personMergeRefusal is why a merge that replayed a PersonMerged cannot be
// reverted (#2232 tracks lifting it). %s are the merged person and the
// survivor.
const personMergeRefusal = "This merge combined %s into %s. Combining two people can't be undone yet, so this merge can't be reverted. Nothing was changed."

// mergeInverses is the inverse table of ADR-019 §1: every event type a branch
// can hold, and so a merge can replay (branchAwareEventTypes), which
// TestMergeInverses_CoverEveryBranchAwareEventType holds.
var mergeInverses = map[string]mergeInverse{
	"PersonCreated": {kind: kindPerson, undo: "PersonDeleted"},
	"PersonUpdated": {kind: kindPerson, undo: "PersonUpdated"},
	"PersonDeleted": {kind: kindPerson, undo: "PersonRestored"},
	"NameAdded":     {kind: kindPerson, undo: "NameRemoved"},
	"NameUpdated":   {kind: kindPerson, undo: "NameUpdated"},
	"NameRemoved":   {kind: kindPerson, undo: "NameAdded"},
	"PersonMerged":  {kind: kindPerson, refusal: personMergeRefusal},

	"FamilyCreated":           {kind: kindFamily, undo: "FamilyDeleted"},
	"FamilyUpdated":           {kind: kindFamily, undo: "FamilyUpdated"},
	"FamilyDeleted":           {kind: kindFamily, undo: "FamilyRestored"},
	"ChildLinkedToFamily":     {kind: kindFamily, undo: "ChildUnlinkedFromFamily"},
	"ChildUnlinkedFromFamily": {kind: kindFamily, undo: "ChildLinkedToFamily"},

	"LifeEventCreated":   {kind: kindLifeEvent, undo: "LifeEventDeleted"},
	"LifeEventUpdated":   {kind: kindLifeEvent, undo: "LifeEventUpdated"},
	"LifeEventDeleted":   {kind: kindLifeEvent, undo: "LifeEventRestored"},
	"AttributeCreated":   {kind: kindAttribute, undo: "AttributeDeleted"},
	"AttributeUpdated":   {kind: kindAttribute, undo: "AttributeUpdated"},
	"AttributeDeleted":   {kind: kindAttribute, undo: "AttributeRestored"},
	"AssociationCreated": {kind: kindAssociation, undo: "AssociationDeleted"},
	"AssociationUpdated": {kind: kindAssociation, undo: "AssociationUpdated"},
	"AssociationDeleted": {kind: kindAssociation, undo: "AssociationRestored"},

	"SourceCreated":   {kind: kindSource, undo: "SourceDeleted"},
	"SourceUpdated":   {kind: kindSource, undo: "SourceUpdated"},
	"SourceDeleted":   {kind: kindSource, undo: "SourceRestored"},
	"CitationCreated": {kind: kindCitation, undo: "CitationDeleted"},
	"CitationUpdated": {kind: kindCitation, undo: "CitationUpdated"},
	"CitationDeleted": {kind: kindCitation, undo: "CitationRestored"},
	"NoteCreated":     {kind: kindNote, undo: "NoteDeleted"},
	"NoteUpdated":     {kind: kindNote, undo: "NoteUpdated"},
	"NoteDeleted":     {kind: kindNote, undo: "NoteRestored"},

	"MediaCreated":    {kind: kindMedia, undo: "MediaDeleted"},
	"MediaUpdated":    {kind: kindMedia, undo: "MediaUpdated"},
	"MediaDeleted":    {kind: kindMedia, undo: "MediaRestored"},
	"MediaTagCreated": {kind: kindMediaTag, undo: "MediaTagDeleted"},
	"MediaTagUpdated": {kind: kindMediaTag, undo: "MediaTagUpdated"},
	"MediaTagDeleted": {kind: kindMediaTag, undo: "MediaTagRestored"},

	"EvidenceAnalysisCreated":  {kind: kindEvidenceAnalysis, undo: "EvidenceAnalysisDeleted"},
	"EvidenceAnalysisUpdated":  {kind: kindEvidenceAnalysis, undo: "EvidenceAnalysisUpdated"},
	"EvidenceAnalysisDeleted":  {kind: kindEvidenceAnalysis, undo: "EvidenceAnalysisRestored"},
	"EvidenceConflictDetected": {kind: kindEvidenceConflict, undo: "EvidenceConflictDeleted"},
	"EvidenceConflictResolved": {kind: kindEvidenceConflict, undo: "EvidenceConflictResolved"},
	"ResearchLogCreated":       {kind: kindResearchLog, undo: "ResearchLogDeleted"},
	"ResearchLogUpdated":       {kind: kindResearchLog, undo: "ResearchLogUpdated"},
	"ResearchLogDeleted":       {kind: kindResearchLog, undo: "ResearchLogRestored"},
	"ProofSummaryCreated":      {kind: kindProofSummary, undo: "ProofSummaryDeleted"},
	"ProofSummaryUpdated":      {kind: kindProofSummary, undo: "ProofSummaryUpdated"},
	"ProofSummaryDeleted":      {kind: kindProofSummary, undo: "ProofSummaryRestored"},

	"DuplicateDismissed": {kind: kindDuplicatePair, undo: "DuplicateRestored"},
	"DuplicateRestored":  {kind: kindDuplicatePair, undo: "DuplicateDismissed"},
}
