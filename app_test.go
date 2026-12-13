package main

import (
	"context"
	"path/filepath"
	"strings"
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

func TestAgyCommandEnvDisablesAutoUpdate(t *testing.T) {
	env := agyCommandEnv([]string{"PATH=C:\\Windows", "agy_cli_disable_auto_update=false", "FOO=bar"})
	var matches []string
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "AGY_CLI_DISABLE_AUTO_UPDATE") {
			matches = append(matches, kv)
		}
	}
	if len(matches) != 1 || matches[0] != "AGY_CLI_DISABLE_AUTO_UPDATE=true" {
		t.Fatalf("expected single AGY_CLI_DISABLE_AUTO_UPDATE=true entry, got %v", matches)
	}
}

func TestStoreCredentialPersistence(t *testing.T) {
	tmp := t.TempDir()
	s := &Store{
		filePath: filepath.Join(tmp, "state.json"),
		state: PersistedState{
			Accounts: []AccountProfile{},
			Settings: defaultSettings(),
		},
	}
	s.UpsertActiveSync("alpha@gmail.com", "Google OAuth", nil, CreditsInfo{}, "")
	sealed, err := protectSecret([]byte(`{"token":{"refresh_token":"x"},"id_token_email":"alpha@gmail.com"}`))
	if err != nil {
		t.Fatalf("protectSecret: %v", err)
	}
	s.SaveCredential("alpha@gmail.com", sealed)

	got := s.CredentialFor("alpha@gmail.com")
	if len(got) == 0 {
		t.Fatal("expected stored credential")
	}
	plain, err := unprotectSecret(got)
	if err != nil {
		t.Fatalf("unprotectSecret: %v", err)
	}
	if string(plain) != `{"token":{"refresh_token":"x"},"id_token_email":"alpha@gmail.com"}` {
		t.Fatalf("unexpected credential round-trip: %q", plain)
	}

	// Must survive a reload (persisted in state.json).
	reloaded := &Store{
		filePath: s.filePath,
		state:    PersistedState{Accounts: []AccountProfile{}, Settings: defaultSettings()},
	}
	reloaded.load()
	if len(reloaded.CredentialFor("alpha@gmail.com")) == 0 {
		t.Fatal("expected credential after reload")
	}
	if !reloaded.GetState().Accounts[0].HasCredential {
		t.Fatal("expected HasCredential after reload")
	}
}

func TestKeyringRoundTrip(t *testing.T) {
	blob, err := readAgyCredential()
	if err != nil {
		t.Fatalf("readAgyCredential: %v", err)
	}
	if len(blob) == 0 {
		t.Skip("agy chưa đăng nhập — không có credential để kiểm tra")
	}
	email := credentialEmail(blob)
	if email == "" {
		t.Fatalf("credential blob không có id_token_email")
	}
	if err := writeAgyCredential(blob); err != nil {
		t.Fatalf("writeAgyCredential: %v", err)
	}
	again, err := readAgyCredential()
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if string(again) != string(blob) {
		t.Fatal("credential blob changed after write-back")
	}

	c := NewAgyClient()
	if !c.Installed() {
		t.Skip("agy CLI not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	status, err := c.GetAuthStatus(ctx)
	if err != nil {
		t.Fatalf("GetAuthStatus: %v", err)
	}
	if !status.SignedIn || !strings.EqualFold(status.Email, email) {
		t.Fatalf("agy không nhận credential vừa ghi: signedIn=%v email=%q (want %q)", status.SignedIn, status.Email, email)
	}
}

func TestSwitchToStoredCredentialEndToEnd(t *testing.T) {
	blob, err := readAgyCredential()
	if err != nil || len(blob) == 0 {
		t.Skip("agy chưa đăng nhập — không có credential để kiểm tra")
	}
	email := credentialEmail(blob)
	if email == "" {
		t.Skip("credential blob thiếu id_token_email")
	}

	tmp := t.TempDir()
	s := &Store{
		filePath: filepath.Join(tmp, "state.json"),
		state:    PersistedState{Accounts: []AccountProfile{}, Settings: defaultSettings()},
	}
	s.UpsertActiveSync(email, "Google OAuth", nil, CreditsInfo{}, "")
	app := &App{store: s, agy: NewAgyClient()}

	// Capture exactly like a normal sync does.
	app.captureActiveCredential(email)
	if !s.HasCredential(email) {
		t.Fatal("captureActiveCredential did not store a credential")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Wipe the live session, then switch back with the saved credential.
	if err := app.agy.Logout(ctx); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if !app.switchToStoredCredential(ctx, email) {
		t.Fatal("switchToStoredCredential failed to restore the saved session")
	}
	status, err := app.agy.GetAuthStatus(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.SignedIn || !strings.EqualFold(status.Email, email) {
		t.Fatalf("expected %q signed in, got %q", email, status.Email)
	}
	groups, err := app.agy.GetUsage(ctx)
	if err != nil || len(groups) == 0 {
		t.Fatalf("usage after switch: groups=%d err=%v", len(groups), err)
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
