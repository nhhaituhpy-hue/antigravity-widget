package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreMultiAccountAndCycle(t *testing.T) {
	tmp := t.TempDir()
	s := &Store{
		filePath: filepath.Join(tmp, "state.json"),
		state: PersistedState{
			Accounts: []AccountProfile{},
			Settings: defaultSettings(),
		},
	}

	s.UpsertActiveSync("alpha@gmail.com", "Google OAuth", []QuotaGroup{
		{Name: "Gemini Models", Buckets: []QuotaBucket{{ID: "gemini-5h", Window: "5h", RemainingFraction: 0.92}}},
	}, CreditsInfo{Available: true, RemainingCredits: 10}, "")

	s.UpsertActiveSync("beta@gmail.com", "Google OAuth", []QuotaGroup{
		{Name: "Gemini Models", Buckets: []QuotaBucket{{ID: "gemini-5h", Window: "5h", RemainingFraction: 0.45}}},
	}, CreditsInfo{Available: true, RemainingCredits: 0}, "")

	st := s.GetState()
	if len(st.Accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(st.Accounts))
	}
	if st.SelectedEmail != "alpha@gmail.com" {
		t.Fatalf("expected initial selected alpha@gmail.com, got %q", st.SelectedEmail)
	}

	next := s.CycleAccount(1)
	if next != "beta@gmail.com" {
		t.Fatalf("expected cycle +1 -> beta@gmail.com, got %q", next)
	}
	prev := s.CycleAccount(-1)
	if prev != "alpha@gmail.com" {
		t.Fatalf("expected cycle -1 -> alpha@gmail.com, got %q", prev)
	}

	s.RenameAccount("beta@gmail.com", "Tài khoản Pro #2")
	st = s.GetState()
	if st.Accounts[1].Label != "Tài khoản Pro #2" {
		t.Fatalf("expected renamed label, got %q", st.Accounts[1].Label)
	}

	// Reload from disk to verify persistence
	reloaded := &Store{
		filePath: s.filePath,
		state:    PersistedState{Accounts: []AccountProfile{}, Settings: defaultSettings()},
	}
	reloaded.load()
	if len(reloaded.GetState().Accounts) != 2 {
		t.Fatalf("expected 2 persisted accounts after reload, got %d", len(reloaded.GetState().Accounts))
	}
}

func TestExtractJSONObject(t *testing.T) {
	raw := "Warning: something\n{\"status\":\"SUCCESS\",\"val\":1}\n"
	got := extractJSONObject(raw)
	if got != `{"status":"SUCCESS","val":1}` {
		t.Fatalf("unexpected extracted json: %q", got)
	}
}

func TestLiveAgyClient(t *testing.T) {
	c := NewAgyClient()
	if !c.Installed() {
		t.Skip("agy CLI not installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	auth, err := c.GetAuthStatus(ctx)
	if err != nil {
		t.Fatalf("GetAuthStatus error: %v", err)
	}
	t.Logf("Auth: signedIn=%v email=%q method=%q", auth.SignedIn, auth.Email, auth.Method)

	if auth.SignedIn {
		groups, err := c.GetUsage(ctx)
		if err != nil {
			t.Fatalf("GetUsage error: %v", err)
		}
		if len(groups) == 0 {
			t.Fatalf("expected non-empty usage groups")
		}
		t.Logf("Usage groups: %d (first=%q, buckets=%d)", len(groups), groups[0].Name, len(groups[0].Buckets))

		credits, err := c.GetCredits(ctx)
		if err != nil {
			t.Fatalf("GetCredits error: %v", err)
		}
		t.Logf("Credits: available=%v remaining=%d upgrade=%q", credits.Available, credits.RemainingCredits, credits.UpgradeURI)
	}
}
