package core

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Store is the single source of truth for Session/Message/Run/Invocation/Evidence.
type Store struct {
	db   *sql.DB
	path string
}

type Session struct {
	ID            string `json:"session_id"`
	AgentID       string `json:"agent_id"`
	AgentVersion  string `json:"agent_version"`
	ActiveRunID   string `json:"active_run_id,omitempty"`
	ActiveAttempt int    `json:"active_attempt,omitempty"`
	CreatedAt     string `json:"created_at"`
}

type Message struct {
	ID        string `json:"message_id"`
	SessionID string `json:"session_id"`
	RunID     string `json:"run_id,omitempty"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

type Run struct {
	ID           string  `json:"run_id"`
	SessionID    string  `json:"session_id"`
	Attempt      int     `json:"attempt"`
	Status       string  `json:"status"`
	WaitReason   *string `json:"wait_reason"`
	RootRunID    string  `json:"root_run_id"`
	ParentRunID  string  `json:"parent_run_id,omitempty"`
	DelegateInv  string  `json:"delegate_invocation_id,omitempty"`
	ClientReqID  string  `json:"client_request_id"`
	AgentID      string  `json:"agent_id"`
	AgentVersion string  `json:"agent_version"`
	Model        string  `json:"model"`
	PromptHash   string  `json:"prompt_hash"`
	Readiness    string  `json:"repo_readiness"`
	Generation   string  `json:"repo_generation,omitempty"`
	RefusalCode  string  `json:"refusal_code,omitempty"`
	Steps        int     `json:"steps"`
	Tokens       int     `json:"tokens"`
	ToolFailures int     `json:"tool_failures"`
	Error        string  `json:"error,omitempty"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

type Invocation struct {
	ID        string `json:"invocation_id"`
	RunID     string `json:"run_id"`
	Attempt   int    `json:"attempt"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Input     string `json:"input_summary"`
	Status    string `json:"status"`
	Output    string `json:"output_summary,omitempty"`
	Error     string `json:"error,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type Evidence struct {
	ID           string `json:"evidence_id"`
	RunID        string `json:"run_id"`
	InvocationID string `json:"invocation_id"`
	Path         string `json:"path"`
	LineStart    int    `json:"line_start"`
	LineEnd      int    `json:"line_end"`
	Hash         string `json:"hash"`
	Generation   string `json:"generation,omitempty"`
	IndexStale   bool   `json:"index_stale"`
	Verified     bool   `json:"verified"`
}

var ErrSessionBusy = errors.New("session_busy")
var ErrStaleOwner = errors.New("stale_owner")

func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrateStore(db); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path}
	_ = s
	if err := s.Reconcile(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error   { return s.db.Close() }
func (s *Store) dbPath() string { return filepath.Dir(s.path) }
func (s *Store) DB() *sql.DB    { return s.db }

func migrateStore(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS sessions(
			session_id TEXT PRIMARY KEY, agent_id TEXT, agent_version TEXT,
			active_run_id TEXT, active_attempt INTEGER DEFAULT 0, created_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS messages(
			message_id TEXT PRIMARY KEY, session_id TEXT, run_id TEXT, role TEXT,
			content TEXT, created_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS runs(
			run_id TEXT PRIMARY KEY, session_id TEXT, attempt INTEGER, status TEXT,
			wait_reason TEXT, root_run_id TEXT, parent_run_id TEXT, delegate_invocation_id TEXT,
			client_request_id TEXT,
			agent_id TEXT, agent_version TEXT, model TEXT, prompt_hash TEXT,
			repo_readiness TEXT, repo_generation TEXT, refusal_code TEXT,
			steps INTEGER DEFAULT 0, tokens INTEGER DEFAULT 0, tool_failures INTEGER DEFAULT 0,
			error TEXT, created_at TEXT, updated_at TEXT,
			UNIQUE(session_id, client_request_id))`,
		`CREATE TABLE IF NOT EXISTS invocations(
			invocation_id TEXT PRIMARY KEY, run_id TEXT, attempt INTEGER, kind TEXT,
			name TEXT, input_summary TEXT, status TEXT, output_summary TEXT,
			error TEXT, created_at TEXT, updated_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS evidence(
			evidence_id TEXT PRIMARY KEY, run_id TEXT, invocation_id TEXT,
			path TEXT, line_start INTEGER, line_end INTEGER, hash TEXT,
			generation TEXT, index_stale INTEGER, verified INTEGER)`,
		`CREATE TABLE IF NOT EXISTS artifacts(
			artifact_id TEXT PRIMARY KEY, run_id TEXT, path TEXT, size INTEGER, created_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS rule_refs(
			run_id TEXT, path TEXT, scope TEXT, hash TEXT, trust TEXT, order_index INTEGER)`,
		`CREATE TABLE IF NOT EXISTS rule_conflicts(run_id TEXT, detail TEXT)`,
		`CREATE TABLE IF NOT EXISTS audit(
			audit_id TEXT PRIMARY KEY, run_id TEXT, attempt INTEGER, event TEXT,
			detail TEXT, created_at TEXT)`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// Reconcile marks leftover non-terminal runs interrupted on startup.
func (s *Store) Reconcile() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT run_id, session_id, attempt, status FROM runs
		WHERE status NOT IN ('completed','failed','cancelled','interrupted')`)
	if err != nil {
		return err
	}
	type row struct {
		id, sess, status string
		attempt          int
	}
	var found []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.sess, &r.attempt, &r.status); err == nil {
			found = append(found, r)
		}
	}
	rows.Close()
	for _, r := range found {
		if _, err := tx.Exec(`UPDATE runs SET status='interrupted', updated_at=? WHERE run_id=?`, now(), r.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE invocations SET status='unknown', updated_at=? WHERE run_id=? AND attempt=? AND status IN ('registered','running')`, now(), r.id, r.attempt); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE sessions SET active_run_id=NULL, active_attempt=0 WHERE session_id=? AND active_run_id=?`, r.sess, r.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO audit(audit_id,run_id,attempt,event,detail,created_at) VALUES(?,?,?,?,?,?)`,
			newID("aud_"), r.id, r.attempt, "startup_reconcile", r.status, now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) CreateSession(agentID, agentVersion string) (*Session, error) {
	sess := &Session{ID: newID("sess_"), AgentID: agentID, AgentVersion: agentVersion, CreatedAt: now()}
	_, err := s.db.Exec(`INSERT INTO sessions(session_id,agent_id,agent_version,created_at) VALUES(?,?,?,?)`,
		sess.ID, sess.AgentID, sess.AgentVersion, sess.CreatedAt)
	return sess, err
}

func (s *Store) ListSessions() ([]Session, error) {
	rows, err := s.db.Query(`SELECT session_id,agent_id,agent_version,COALESCE(active_run_id,''),COALESCE(active_attempt,0),created_at FROM sessions ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		if err := rows.Scan(&x.ID, &x.AgentID, &x.AgentVersion, &x.ActiveRunID, &x.ActiveAttempt, &x.CreatedAt); err == nil {
			out = append(out, x)
		}
	}
	return out, nil
}

func (s *Store) GetSession(id string) (*Session, error) {
	var x Session
	err := s.db.QueryRow(`SELECT session_id,agent_id,agent_version,COALESCE(active_run_id,''),COALESCE(active_attempt,0),created_at FROM sessions WHERE session_id=?`, id).
		Scan(&x.ID, &x.AgentID, &x.AgentVersion, &x.ActiveRunID, &x.ActiveAttempt, &x.CreatedAt)
	return &x, err
}

// Admit is the only entry point for a new user turn: user message, preparing
// run and active owner are committed in one transaction.
func (s *Store) Admit(sessionID, content, clientRequestID, model, promptHash, readiness, generation string) (*Run, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Idempotency takes precedence over the busy check: a retried request
	// must return the same run_id, not session_busy.
	var existing string
	err = tx.QueryRow(`SELECT run_id FROM runs WHERE session_id=? AND client_request_id=?`, sessionID, clientRequestID).Scan(&existing)
	if err == nil {
		var r Run
		if err := scanRun(tx.QueryRow(`SELECT `+runCols+` FROM runs WHERE run_id=?`, existing), &r); err == nil {
			return &r, tx.Commit()
		}
	}
	var active string
	var attempt int
	if err := tx.QueryRow(`SELECT COALESCE(active_run_id,''),COALESCE(active_attempt,0) FROM sessions WHERE session_id=?`, sessionID).
		Scan(&active, &attempt); err != nil {
		return nil, err
	}
	if active != "" {
		var status string
		_ = tx.QueryRow(`SELECT status FROM runs WHERE run_id=?`, active).Scan(&status)
		if status != "completed" && status != "failed" && status != "cancelled" {
			return nil, ErrSessionBusy
		}
	}
	msgID := newID("msg_")
	if _, err := tx.Exec(`INSERT INTO messages(message_id,session_id,run_id,role,content,created_at) VALUES(?,?,?,?,?,?)`,
		msgID, sessionID, "", "user", content, now()); err != nil {
		return nil, err
	}
	var agentID, agentVersion string
	_ = tx.QueryRow(`SELECT agent_id,agent_version FROM sessions WHERE session_id=?`, sessionID).Scan(&agentID, &agentVersion)
	run := &Run{
		ID: newID("run_"), SessionID: sessionID, Attempt: 1, Status: "preparing",
		RootRunID: "", ClientReqID: clientRequestID, AgentID: agentID, AgentVersion: agentVersion,
		Model: model, PromptHash: promptHash, Readiness: readiness, Generation: generation,
		CreatedAt: now(), UpdatedAt: now(),
	}
	run.RootRunID = run.ID
	if _, err := tx.Exec(`INSERT INTO runs(run_id,session_id,attempt,status,root_run_id,parent_run_id,delegate_invocation_id,
		client_request_id,agent_id,agent_version,model,prompt_hash,repo_readiness,repo_generation,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		run.ID, run.SessionID, run.Attempt, run.Status, run.RootRunID, nil, nil, run.ClientReqID,
		run.AgentID, run.AgentVersion, run.Model, run.PromptHash, run.Readiness, run.Generation,
		run.CreatedAt, run.UpdatedAt); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE messages SET run_id=? WHERE message_id=?`, run.ID, msgID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE sessions SET active_run_id=?, active_attempt=? WHERE session_id=?`,
		run.ID, run.Attempt, sessionID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return run, nil
}

const runCols = `run_id,session_id,attempt,status,wait_reason,root_run_id,
	COALESCE(parent_run_id,''),COALESCE(delegate_invocation_id,''),client_request_id,
	agent_id,agent_version,model,prompt_hash,repo_readiness,COALESCE(repo_generation,''),
	COALESCE(refusal_code,''),steps,tokens,tool_failures,COALESCE(error,''),created_at,updated_at`

type scanner interface{ Scan(...any) error }

func scanRun(row scanner, r *Run) error {
	var waitReason, generation, refusal, errText sql.NullString
	err := row.Scan(&r.ID, &r.SessionID, &r.Attempt, &r.Status, &waitReason, &r.RootRunID,
		&r.ParentRunID, &r.DelegateInv, &r.ClientReqID, &r.AgentID, &r.AgentVersion, &r.Model, &r.PromptHash, &r.Readiness,
		&generation, &refusal, &r.Steps, &r.Tokens, &r.ToolFailures, &errText, &r.CreatedAt, &r.UpdatedAt)
	if waitReason.Valid {
		r.WaitReason = &waitReason.String
	}
	r.Generation, r.RefusalCode, r.Error = generation.String, refusal.String, errText.String
	return err
}

func (s *Store) GetRun(id string) (*Run, error) {
	var r Run
	err := scanRun(s.db.QueryRow(`SELECT `+runCols+` FROM runs WHERE run_id=?`, id), &r)
	return &r, err
}

// CAS transitions enforce the documented state machine.
func (s *Store) Transition(runID string, from, to string, waitReason *string) error {
	allowed := map[string][]string{
		"preparing":   {"running", "cancelling", "failed", "interrupted"},
		"running":     {"waiting", "cancelling", "completed", "failed", "interrupted"},
		"waiting":     {"running", "cancelling", "failed", "interrupted"},
		"cancelling":  {"cancelled", "completed", "failed", "interrupted"},
		"interrupted": {"preparing"},
	}
	ok := false
	for _, t := range allowed[from] {
		if t == to {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("illegal transition %s -> %s", from, to)
	}
	if from == "interrupted" && to == "preparing" {
		return errors.New("resume is V2+ only")
	}
	res, err := s.db.Exec(`UPDATE runs SET status=?, wait_reason=?, updated_at=?
		WHERE run_id=? AND status=?`, to, waitReason, now(), runID, from)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrStaleOwner
	}
	return nil
}

func (s *Store) RegisterInvocation(runID string, attempt int, kind, name, input string) (*Invocation, error) {
	inv := &Invocation{ID: newID("inv_"), RunID: runID, Attempt: attempt, Kind: kind,
		Name: name, Input: input, Status: "running", CreatedAt: now(), UpdatedAt: now()}
	_, err := s.db.Exec(`INSERT INTO invocations(invocation_id,run_id,attempt,kind,name,input_summary,status,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, inv.ID, inv.RunID, inv.Attempt, inv.Kind, inv.Name, inv.Input, inv.Status, inv.CreatedAt, inv.UpdatedAt)
	return inv, err
}

// FinishInvocation uses the owner guard; stale callbacks only append audit.
func (s *Store) FinishInvocation(inv *Invocation, output, errText string) error {
	var status, attemptStr string
	var activeAttempt int
	err := s.db.QueryRow(`SELECT status, COALESCE(active_attempt,0) FROM runs r JOIN sessions s ON s.active_run_id=r.run_id WHERE r.run_id=?`, inv.RunID).
		Scan(&status, &activeAttempt)
	if err != nil || activeAttempt != inv.Attempt {
		return s.Audit(inv.RunID, inv.Attempt, "discarded_callback", "stale_owner")
	}
	attemptStr = fmt.Sprint(inv.Attempt)
	st := "completed"
	if errText != "" {
		st = "failed"
	}
	_, err = s.db.Exec(`UPDATE invocations SET status=?, output_summary=?, error=?, updated_at=?
		WHERE invocation_id=? AND attempt=?`, st, output, errText, now(), inv.ID, inv.Attempt)
	if err == nil && st == "failed" {
		_, _ = s.db.Exec(`UPDATE runs SET tool_failures=tool_failures+1 WHERE run_id=?`, inv.RunID)
	}
	_ = attemptStr
	return err
}

func (s *Store) AddEvidence(e Evidence) error {
	_, err := s.db.Exec(`INSERT INTO evidence(evidence_id,run_id,invocation_id,path,line_start,line_end,hash,generation,index_stale,verified)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, e.ID, e.RunID, e.InvocationID, e.Path, e.LineStart, e.LineEnd,
		e.Hash, e.Generation, boolInt(e.IndexStale), boolInt(e.Verified))
	return err
}

func (s *Store) AddArtifact(runID, path string, size int) (string, error) {
	id := newID("art_")
	_, err := s.db.Exec(`INSERT INTO artifacts(artifact_id,run_id,path,size,created_at) VALUES(?,?,?,?,?)`,
		id, runID, path, size, now())
	return id, err
}

func (s *Store) Audit(runID string, attempt int, event, detail string) error {
	_, err := s.db.Exec(`INSERT INTO audit(audit_id,run_id,attempt,event,detail,created_at) VALUES(?,?,?,?,?,?)`,
		newID("aud_"), runID, attempt, event, detail, now())
	return err
}

func (s *Store) AppendAssistant(runID, sessionID, content string, steps, tokens int, refusal string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO messages(message_id,session_id,run_id,role,content,created_at) VALUES(?,?,?,?,?,?)`,
		newID("msg_"), sessionID, runID, "assistant", content, now())
	if err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE runs SET status='completed', steps=?, tokens=?, refusal_code=?, updated_at=?
		WHERE run_id=? AND attempt=1 AND status IN ('running','waiting','cancelling')`, steps, tokens, refusal, now(), runID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrStaleOwner
	}
	if _, err := tx.Exec(`UPDATE sessions SET active_run_id=NULL, active_attempt=0 WHERE session_id=? AND active_run_id=?`,
		sessionID, runID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FailRun(runID, sessionID, errText string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE runs SET status='failed', error=?, updated_at=? WHERE run_id=? AND status NOT IN ('completed','cancelled')`,
		errText, now(), runID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE sessions SET active_run_id=NULL, active_attempt=0 WHERE session_id=? AND active_run_id=?`,
		sessionID, runID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Messages(sessionID string) ([]Message, error) {
	rows, err := s.db.Query(`SELECT message_id,session_id,COALESCE(run_id,''),role,content,created_at FROM messages WHERE session_id=? ORDER BY created_at`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.RunID, &m.Role, &m.Content, &m.CreatedAt); err == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *Store) RunJSON(runID string) (string, error) {
	r, err := s.GetRun(runID)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(r)
	return string(b), err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AddRuleRef records one Rule actually assembled into this Run's context.
func (s *Store) AddRuleRef(runID, path, scope, hash, trust string, order int) error {
	_, err := s.db.Exec(`INSERT INTO rule_refs(run_id,path,scope,hash,trust,order_index) VALUES(?,?,?,?,?,?)`,
		runID, path, scope, hash, trust, order)
	return err
}

func (s *Store) AddRuleConflict(runID, detail string) error {
	_, err := s.db.Exec(`INSERT INTO rule_conflicts(run_id,detail) VALUES(?,?)`, runID, detail)
	return err
}

func (s *Store) RuleRefs(runID string) ([]map[string]any, []string, error) {
	rows, err := s.db.Query(`SELECT path,scope,hash,trust,order_index FROM rule_refs WHERE run_id=? ORDER BY order_index`, runID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var refs []map[string]any
	for rows.Next() {
		var path, scope, hash, trust string
		var order int
		if rows.Scan(&path, &scope, &hash, &trust, &order) == nil {
			refs = append(refs, map[string]any{"path": path, "scope": scope, "hash": hash,
				"trust": trust, "order": order})
		}
	}
	crows, err := s.db.Query(`SELECT detail FROM rule_conflicts WHERE run_id=?`, runID)
	if err != nil {
		return refs, nil, nil
	}
	defer crows.Close()
	var conflicts []string
	for crows.Next() {
		var d string
		if crows.Scan(&d) == nil {
			conflicts = append(conflicts, d)
		}
	}
	return refs, conflicts, nil
}
