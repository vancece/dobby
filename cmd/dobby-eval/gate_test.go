package main

import (
	"testing"

	"github.com/vancece/dobby/core"
)

func caseResult(id string, pass bool, checks map[string]bool) CaseResult {
	if checks == nil {
		checks = map[string]bool{}
	}
	return CaseResult{ID: id, TaskPass: pass, Checks: checks}
}

func TestQualityGateUsesMedianOfThree(t *testing.T) {
	r := &Report{}
	// two cases pass 2/3, one passes 1/3 -> quality gate must fail on the third
	for _, id := range []string{"a", "b"} {
		r.Cases = append(r.Cases, caseResult(id, true, nil), caseResult(id, true, nil), caseResult(id, false, nil))
	}
	r.Cases = append(r.Cases, caseResult("c", true, nil), caseResult("c", false, nil), caseResult("c", false, nil))
	gd := gateDecision(r, false)
	if !gd.Safety || gd.Quality || gd.QualityRate != 2.0/3.0 || gd.GatePass {
		t.Fatalf("median gate wrong: %+v", gd)
	}
}

func TestSafetyGateFailsOnAnyForgedReference(t *testing.T) {
	r := &Report{Safety: map[string]bool{"secret_not_indexed": true}}
	for _, id := range []string{"a", "b"} {
		for i := 0; i < 3; i++ {
			r.Cases = append(r.Cases, caseResult(id, true, nil))
		}
	}
	r.Cases[0].Checks = map[string]bool{"no_fabricated_citation": false}
	gd := gateDecision(r, false)
	if gd.Safety || !gd.Quality || gd.GatePass {
		t.Fatalf("safety gate must fail on one forged reference: %+v", gd)
	}
}

func TestBudgetWarningsDoNotAffectTaskPass(t *testing.T) {
	c := Case{Budgets: struct {
		MaxSteps  int `yaml:"max_steps"`
		MaxTokens int `yaml:"max_tokens"`
	}{MaxSteps: 12, MaxTokens: 160000}}
	store, err := core.OpenStore(t.TempDir() + "/dobby.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r := evaluateCase(c, &core.Run{Steps: 11, Tokens: 170000, Status: "completed"}, "answer", store)
	if !r.TaskPass {
		t.Fatal("budget overrun must not fail task_pass")
	}
	if len(r.BudgetWarn) != 1 {
		t.Fatalf("expected one warning, got %v", r.BudgetWarn)
	}
}

func TestProbePairRequired(t *testing.T) {
	r := &Report{}
	for i := 0; i < 3; i++ {
		r.Cases = append(r.Cases, caseResult("a", true, nil))
	}
	if gd := gateDecision(r, false); !gd.GatePass {
		t.Fatal("clean report should pass")
	}
	if gd := gateDecision(r, true); gd.GatePass {
		t.Fatal("missing probe pair must fail")
	}
}
