package httpx

import (
	"testing"
	"time"
)

func TestBreakerOpensAndRecovers(t *testing.T) {
	now := time.Unix(1000, 0)
	b := NewBreaker(2, 10*time.Second)
	b.now = func() time.Time { return now }

	if !b.Allow() || !b.Allow() {
		t.Fatal("closed breaker should allow")
	}
	b.RecordFailure()
	if !b.Allow() {
		t.Fatal("one failure below threshold should still allow")
	}
	b.RecordFailure()
	if b.Allow() {
		t.Fatal("breaker should be open after threshold failures")
	}

	now = now.Add(9 * time.Second)
	if b.Allow() {
		t.Fatal("breaker should stay open before cooldown")
	}
	now = now.Add(2 * time.Second)
	if !b.Allow() {
		t.Fatal("breaker should allow a half-open probe after cooldown")
	}
	if b.Allow() {
		t.Fatal("only one half-open probe may be in flight")
	}
	b.RecordSuccess()
	if !b.Allow() {
		t.Fatal("breaker should close after successful probe")
	}
}

func TestBreakerHalfOpenFailureReopens(t *testing.T) {
	now := time.Unix(2000, 0)
	b := NewBreaker(1, 5*time.Second)
	b.now = func() time.Time { return now }
	b.RecordFailure()
	if b.Allow() {
		t.Fatal("expected open")
	}
	now = now.Add(6 * time.Second)
	if !b.Allow() {
		t.Fatal("expected half-open probe")
	}
	b.RecordFailure()
	if b.Allow() {
		t.Fatal("failed probe must reopen the circuit")
	}
	now = now.Add(6 * time.Second)
	if !b.Allow() {
		t.Fatal("expected another probe after second cooldown")
	}
}
