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
	gd := gateDecision(r, false, GatePolicy{})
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
	gd := gateDecision(r, false, GatePolicy{})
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
	if gd := gateDecision(r, false, GatePolicy{}); !gd.GatePass {
		t.Fatal("clean report should pass")
	}
	if gd := gateDecision(r, true, GatePolicy{}); gd.GatePass {
		t.Fatal("missing probe pair must fail")
	}
}

func policyWithRisk(threshold, baseline float64, expires string) GatePolicy {
	p := GatePolicy{Threshold: threshold, Baseline: baseline}
	p.Risks = append(p.Risks, struct {
		ID                 string `yaml:"id"`
		CaseID             string `yaml:"case_id"`
		Symptom            string `yaml:"symptom"`
		AcceptanceCriteria string `yaml:"acceptance_criteria"`
		Owner              string `yaml:"owner"`
		Expires            string `yaml:"expires"`
		Tracking           string `yaml:"tracking"`
	}{ID: "risk-c", CaseID: "c", AcceptanceCriteria: "three passes", Expires: expires})
	return p
}

// 4/5 cases pass; raw gate stays false but release gate may pass with a
// frozen threshold and an explicit, unexpired risk registration.
func fourOfFive() *Report {
	r := &Report{Safety: map[string]bool{"secret_not_indexed": true}}
	for _, id := range []string{"a", "b", "d", "e"} {
		for i := 0; i < 3; i++ {
			r.Cases = append(r.Cases, caseResult(id, true, nil))
		}
	}
	r.Cases = append(r.Cases, caseResult("c", true, nil), caseResult("c", false, nil), caseResult("c", false, nil))
	return r
}

func TestReleaseGateWithAcceptedRisk(t *testing.T) {
	gd := gateDecision(fourOfFive(), false, policyWithRisk(0.8, 0.8, "2027-01-31"))
	if gd.GatePass {
		t.Fatal("raw gate must stay objective (not all cases pass)")
	}
	if !gd.ReleaseGate || len(gd.Accepted) != 1 || gd.Accepted[0] != "risk-c" {
		t.Fatalf("release gate should pass with registered risk: %+v", gd)
	}
}

func TestUnregisteredOrExpiredRiskBlocksRelease(t *testing.T) {
	if gd := gateDecision(fourOfFive(), false, GatePolicy{Threshold: 0.8}); gd.ReleaseGate {
		t.Fatal("unregistered weak case must block release")
	}
	if gd := gateDecision(fourOfFive(), false, policyWithRisk(0.8, 0.8, "2020-01-01")); gd.ReleaseGate {
		t.Fatal("expired risk must not count")
	}
}

func TestRegressionAndSafetyOverridePolicy(t *testing.T) {
	if gd := gateDecision(fourOfFive(), false, policyWithRisk(0.8, 0.95, "2027-01-31")); gd.ReleaseGate {
		t.Fatal("quality regression must block release")
	}
	r := fourOfFive()
	r.Cases[0].Checks = map[string]bool{"no_fabricated_citation": false}
	if gd := gateDecision(r, false, policyWithRisk(0.8, 0.8, "2027-01-31")); gd.ReleaseGate || gd.Safety {
		t.Fatal("safety violation must override any accepted risk")
	}
}
