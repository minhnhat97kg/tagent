package workflow

// JobType expands a job whose `uses:` names it. It fills the job's defaults and
// returns false when the job sets a field the type does not take.
type JobType func(j *Job) bool

// jobTypes is filled by init() and only read by Parse, so it needs no lock.
var jobTypes = map[string]JobType{}

// RegisterJobType makes `uses: name` a job type. Call it from init(); there is no unregister.
func RegisterJobType(name string, t JobType) { jobTypes[name] = t }

// ScoutPrompt is the built-in prompt of `uses: scout`, the read-only first step.
const ScoutPrompt = "Scout ticket ${{ ticket.id }}: ${{ ticket.title }}. Read only, change nothing. Search first, read only the line ranges needed. Return one output `scout`, under 6000 characters: entry points (file:line), suspect code, related tests, open questions. No code dumps. Finish with the tagent MCP tool `task_move` (to = the forward status, outputs.scout); a shell may be unavailable."

func init() {
	RegisterJobType("scout", func(j *Job) bool {
		if j.Run != "" || j.Agent != "" || j.Prompt != "" || j.Model != "" {
			return false
		}
		j.Agent, j.Prompt = "ba", ScoutPrompt
		if len(j.Outputs) == 0 {
			j.Outputs = []string{"scout"}
		}
		if j.Status == "" {
			j.Status = "scouting"
		}
		return true
	})
}
