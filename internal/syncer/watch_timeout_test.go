package syncer

import (
	"testing"
	"time"
)

func TestWatchDeadlineState(t *testing.T) {
	now := time.Date(2026, 11, 23, 19, 0, 0, 0, time.UTC)

	// Default 2h
	st := newWatchDeadlineState(now, 0, false)
	if st.unlimited || st.remaining(now) != 2*time.Hour {
		t.Fatalf("expected 2h default, got unlimited=%v rem=%v", st.unlimited, st.remaining(now))
	}

	// Unlimited when noTimeout=true
	inf := newWatchDeadlineState(now, 0, true)
	if !inf.unlimited {
		t.Fatal("expected unlimited=true")
	}
	if exp, _ := inf.adjust(now, -30*time.Minute); exp {
		t.Fatal("unlimited should not expire on adjust")
	}

	// 30m warning trigger
	at1h35m := now.Add(95 * time.Minute) // 25m remaining
	warn, rem := st.shouldWarn30m(at1h35m)
	if !warn || rem != 25*time.Minute {
		t.Fatalf("expected 30m warning at 25m remaining, got warn=%v rem=%v", warn, rem)
	}
	// Should not warn twice in the same window
	if warn2, _ := st.shouldWarn30m(at1h35m.Add(time.Minute)); warn2 {
		t.Fatal("expected duplicate warning suppressed")
	}

	// Extend by +30m -> 55m remaining -> clears warned30m
	exp, newRem := st.adjust(at1h35m, WatchTimeoutStep)
	if exp || newRem != 55*time.Minute || st.warned30m {
		t.Fatalf("expected 55m remaining and warned30m=false, got exp=%v rem=%v warned=%v", exp, newRem, st.warned30m)
	}

	// Reduce by -30m twice -> expires
	exp, newRem = st.adjust(at1h35m, -WatchTimeoutStep)
	if exp || newRem != 25*time.Minute {
		t.Fatalf("expected 25m remaining, got exp=%v rem=%v", exp, newRem)
	}
	exp, _ = st.adjust(at1h35m, -WatchTimeoutStep)
	if !exp {
		t.Fatal("expected expiry when remaining drops <= 0")
	}
}
