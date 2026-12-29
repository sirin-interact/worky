package orchestration

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestAskWhileWorking(t *testing.T) {
	m, plan := fixture(t)
	m.BindWorkerAPI(&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7433})
	plan.Limit = 1
	plan.Tasks = append(plan.Tasks, protocol.TaskSpec{ID: "other", Name: "Other", Mode: "check", Verify: helper("ok")})
	key := start(t, m, plan)
	j := m.claim()
	env := map[string]string{}
	ready, release := m.register(j, env)
	defer release()
	m.change(j, "spawned", func(t *protocol.RunTask) { t.Status = "running" })
	ready()
	worker := func(kind, message string) (string, *protocol.Error) {
		return m.Worker(t.Context(), env["WORKY_WORKER_TOKEN"], protocol.WorkerRequest{Kind: kind, Message: message})
	}
	ask := func() string {
		id, err := worker("ask-async", "Which export format?")
		if err != nil || id == "" {
			t.Fatalf("ask: %s %v", id, err)
		}
		if m.claim() != nil || slots(m.runs[key]) != 1 || m.runs[key].Status != "attention" {
			t.Fatal("asking lent out an occupied slot or lost the question")
		}
		if got, err := worker("check", id); err != nil || got != "" {
			t.Fatal("expected pending", got, err)
		}
		if _, err := worker("ask-async", "duplicate"); err == nil {
			t.Fatal("overwrote question")
		}
		if _, err := worker("note", "finished unrelated edits"); err != nil {
			t.Fatal(err)
		}
		return id
	}
	answer := func(id string) {
		p := target(m.runs[key], "left")
		p.DecisionID, p.Choice = id, "csv"
		send(t, m, "decision.resolve", p)
	}
	first := ask()
	answer(first)
	if m.runs[key].Tasks[0].Status != "running" || m.claim() != nil {
		t.Fatal("early answer consumed a second slot")
	}
	for _, kind := range []string{"check", "wait"} {
		if got, err := worker(kind, first); err != nil || got != "csv" {
			t.Fatal(kind, got, err)
		}
	}
	second := ask()
	if _, err := worker("check", first); err == nil {
		t.Fatal("accepted stale ID")
	}
	returned := make(chan string, 1)
	go func() { v, _ := worker("wait", second); returned <- v }()
	until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "waiting_input" })
	other := m.claim()
	if other == nil || other.task.ID != "other" {
		t.Fatal("wait did not yield")
	}
	answer(second)
	if got, err := worker("check", second); err != nil || got != "" {
		t.Fatal("answer delivered before capacity", got, err)
	}
	if m.claim() != nil || len(returned) != 0 {
		t.Fatal("oversubscribed")
	}
	m.finish(other, result{})
	if m.claim() != nil {
		t.Fatal("started another worker")
	}
	select {
	case v := <-returned:
		if v != "csv" {
			t.Fatal(v)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("worker not resumed")
	}
	if _, err := worker("ask-async", "one more?"); err != nil {
		t.Fatal(err)
	}
	m.finish(j, result{})
	if m.runs[key].Tasks[0].Status != "failed" {
		t.Fatal("accepted unfinished decision")
	}
}

func TestAsyncWaitCanReconnect(t *testing.T) {
	m, plan := fixture(t)
	m.BindWorkerAPI(&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7433})
	key := start(t, m, plan)
	j := m.claim()
	env := map[string]string{}
	ready, release := m.register(j, env)
	defer release()
	m.change(j, "spawned", func(t *protocol.RunTask) { t.Status = "running" })
	ready()
	token := env["WORKY_WORKER_TOKEN"]
	q, err := m.Worker(t.Context(), token, protocol.WorkerRequest{Kind: "ask-async", Message: "format?"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	disconnected := make(chan *protocol.Error, 1)
	go func() {
		_, e := m.Worker(ctx, token, protocol.WorkerRequest{Kind: "wait", Message: q})
		disconnected <- e
	}()
	until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "waiting_input" })
	stop()
	if err := <-disconnected; err == nil {
		t.Fatal("disconnected wait accepted")
	}
	p := target(m.runs[key], "left")
	p.DecisionID, p.Choice = q, "xml"
	send(t, m, "decision.resolve", p)
	if got, err := m.Worker(t.Context(), token, protocol.WorkerRequest{Kind: "wait", Message: q}); err != nil || got != "xml" {
		t.Fatal(got, err)
	}
	m.finish(j, result{err: context.Canceled})
}
