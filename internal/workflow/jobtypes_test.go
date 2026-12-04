package workflow

import "testing"

// registerTestType adds a job type for one test and removes it afterwards.
func registerTestType(t *testing.T, name string, fn JobType) {
	t.Helper()
	RegisterJobType(name, fn)
	t.Cleanup(func() { delete(jobTypes, name) })
}

func TestRegisteredJobTypeExpands(t *testing.T) {
	registerTestType(t, "fake", func(j *Job) bool {
		if j.Run != "" || j.Agent != "" {
			return false
		}
		j.Agent, j.Prompt, j.Outputs = "tester", "check it", []string{"report"}
		return true
	})
	w, e := Parse([]byte("jobs:\n  a: {uses: fake}\n  b: {needs: a, agent: planner}\n"))
	if e != nil || len(w.Jobs) != 2 {
		t.Fatal(w, e)
	}
	a := w.Jobs[0]
	if a.Agent != "tester" || a.Prompt != "check it" || len(a.Outputs) != 1 || a.Outputs[0] != "report" || a.Status != "a" {
		t.Fatalf("fake job %+v", a)
	}
}

func TestRegisteredJobTypeRejectsFieldAtJobLine(t *testing.T) {
	registerTestType(t, "fake", func(j *Job) bool { return j.Run == "" && j.Agent == "" })
	_, e := Parse([]byte("jobs:\n  a: {run: x}\n  b: {uses: fake, run: go test ./...}\n"))
	if ErrorLine(e) != 3 {
		t.Fatalf("want line 3, got %d (%v)", ErrorLine(e), e)
	}
}

func TestRegisteredJobTypeExpansionStillValidated(t *testing.T) {
	// The type sets agent, the job already has run: the shared run-xor-agent check rejects it.
	registerTestType(t, "fake", func(j *Job) bool { j.Agent = "x"; return true })
	if _, e := Parse([]byte("jobs:\n  a: {uses: fake, run: go test ./...}\n")); ErrorLine(e) != 2 {
		t.Fatalf("want line 2, got %v", e)
	}
}

func TestUnknownJobTypeRejected(t *testing.T) {
	if _, e := Parse([]byte("jobs:\n  a: {run: x}\n  b: {uses: nope}\n")); ErrorLine(e) != 3 {
		t.Fatalf("want line 3, got %v", e)
	}
}
