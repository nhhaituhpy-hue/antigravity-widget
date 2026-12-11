package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type QuotaBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description,omitempty"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time,omitempty"`
}

type QuotaGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []QuotaBucket `json:"buckets"`
}

type CreditsInfo struct {
	Available        bool   `json:"available"`
	RemainingCredits int64  `json:"remaining_credits"`
	UpgradeURI       string `json:"upgrade_uri,omitempty"`
}

type AccountProfile struct {
	Email      string       `json:"email"`
	Label      string       `json:"label"`
	AuthMethod string       `json:"auth_method,omitempty"`
	LastSynced string       `json:"last_synced,omitempty"`
	Groups     []QuotaGroup `json:"groups,omitempty"`
	Credits    CreditsInfo  `json:"credits"`
	SyncError  string       `json:"sync_error,omitempty"`
	// Credential holds the DPAPI-sealed agy keyring blob (base64) captured after
	// the first OAuth login, so switching accounts never needs the browser.
	Credential  string `json:"credential,omitempty"`
	CredSavedAt string `json:"cred_saved_at,omitempty"`
	// HasCredential is derived; the sealed blob itself never reaches the UI.
	HasCredential bool `json:"has_credential,omitempty"`
}

type WidgetSettings struct {
	AlwaysOnTop        bool `json:"always_on_top"`
	CompactMode        bool `json:"compact_mode"`
	CloseToTray        bool `json:"close_to_tray"`
	AutoRefreshMinutes int  `json:"auto_refresh_minutes"`
	LaunchAtStartup    bool `json:"launch_at_startup"`
	WindowX            int  `json:"window_x"`
	WindowY            int  `json:"window_y"`
	HasWindowPos       bool `json:"has_window_pos"`
}

type PersistedState struct {
	Accounts      []AccountProfile `json:"accounts"`
	SelectedEmail string           `json:"selected_email"`
	ActiveEmail   string           `json:"active_email"`
	Settings      WidgetSettings   `json:"settings"`
}

type AppSnapshot struct {
	PersistedState
	AgyInstalled bool   `json:"agy_installed"`
	AgyPath      string `json:"agy_path,omitempty"`
	AgyVersion   string `json:"agy_version,omitempty"`
	IsSyncing    bool   `json:"is_syncing"`
	IsAuthFlow   bool   `json:"is_auth_flow"`
	AuthMessage  string `json:"auth_message,omitempty"`
	LastError    string `json:"last_error,omitempty"`
}

type Store struct {
	mu       sync.RWMutex
	filePath string
	state    PersistedState
}

func defaultSettings() WidgetSettings {
	return WidgetSettings{
		AlwaysOnTop:        true,
		CompactMode:        false,
		CloseToTray:        false,
		AutoRefreshMinutes: 5,
		LaunchAtStartup:    false,
	}
}

func appDataDir() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	dir := filepath.Join(base, "AgyWidget")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func NewStore() *Store {
	s := &Store{
		filePath: filepath.Join(appDataDir(), "state.json"),
		state: PersistedState{
			Accounts: []AccountProfile{},
			Settings: defaultSettings(),
		},
	}
	s.load()
	return s
}

func (s *Store) load() {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return
	}
	var loaded PersistedState
	if err := json.Unmarshal(data, &loaded); err != nil {
		return
	}
	if loaded.Accounts == nil {
		loaded.Accounts = []AccountProfile{}
	}
	for i := range loaded.Accounts {
		loaded.Accounts[i].HasCredential = loaded.Accounts[i].Credential != ""
	}
	s.state = loaded
}

func (s *Store) saveLocked() {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, s.filePath)
	}
}

func (s *Store) GetState() PersistedState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := s.state
	cp.Accounts = make([]AccountProfile, len(s.state.Accounts))
	for i, acc := range s.state.Accounts {
		accCopy := acc
		if acc.Groups != nil {
			accCopy.Groups = make([]QuotaGroup, len(acc.Groups))
			for j, g := range acc.Groups {
				gCopy := g
				if g.Buckets != nil {
					gCopy.Buckets = make([]QuotaBucket, len(g.Buckets))
					copy(gCopy.Buckets, g.Buckets)
				}
				accCopy.Groups[j] = gCopy
			}
		}
		cp.Accounts[i] = accCopy
	}
	return cp
}

func (s *Store) GetSettings() WidgetSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Settings
}

func (s *Store) UpdateSettings(fn func(*WidgetSettings)) WidgetSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state.Settings)
	s.saveLocked()
	return s.state.Settings
}

func (s *Store) UpsertActiveSync(email, authMethod string, groups []QuotaGroup, credits CreditsInfo, syncErr string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	email = strings.TrimSpace(email)
	if email == "" {
		s.state.ActiveEmail = ""
		s.saveLocked()
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	s.state.ActiveEmail = email

	idx := -1
	for i, acc := range s.state.Accounts {
		if strings.EqualFold(acc.Email, email) {
			idx = i
			break
		}
	}

	if idx == -1 {
		label := defaultLabelFromEmail(email)
		s.state.Accounts = append(s.state.Accounts, AccountProfile{
			Email:      email,
			Label:      label,
			AuthMethod: authMethod,
			LastSynced: now,
			Groups:     groups,
			Credits:    credits,
			SyncError:  syncErr,
		})
	} else {
		acc := &s.state.Accounts[idx]
		acc.Email = email
		if authMethod != "" {
			acc.AuthMethod = authMethod
		}
		acc.LastSynced = now
		if len(groups) > 0 {
			acc.Groups = groups
		}
		if credits.Available {
			acc.Credits = credits
		}
		acc.SyncError = syncErr
	}

	if s.state.SelectedEmail == "" {
		s.state.SelectedEmail = email
	}
	s.saveLocked()
}

// SaveCredential stores the DPAPI-sealed keyring blob for an account.
func (s *Store) SaveCredential(email string, sealed []byte) {
	email = strings.TrimSpace(email)
	if email == "" || len(sealed) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Accounts {
		if strings.EqualFold(s.state.Accounts[i].Email, email) {
			s.state.Accounts[i].Credential = encodeSecret(sealed)
			s.state.Accounts[i].CredSavedAt = time.Now().UTC().Format(time.RFC3339)
			s.state.Accounts[i].HasCredential = true
			s.saveLocked()
			return
		}
	}
}

// CredentialFor returns the sealed keyring blob saved for an account.
func (s *Store) CredentialFor(email string) []byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.state.Accounts {
		if strings.EqualFold(s.state.Accounts[i].Email, email) {
			return decodeSecret(s.state.Accounts[i].Credential)
		}
	}
	return nil
}

func (s *Store) HasCredential(email string) bool {
	return len(s.CredentialFor(email)) > 0
}

func (s *Store) SetActiveEmail(email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.ActiveEmail = strings.TrimSpace(email)
	s.saveLocked()
}

func (s *Store) SelectAccount(email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, acc := range s.state.Accounts {
		if strings.EqualFold(acc.Email, email) {
			s.state.SelectedEmail = acc.Email
			s.saveLocked()
			return
		}
	}
}

func (s *Store) CycleAccount(delta int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.state.Accounts)
	if n == 0 {
		return ""
	}
	cur := 0
	for i, acc := range s.state.Accounts {
		if strings.EqualFold(acc.Email, s.state.SelectedEmail) {
			cur = i
			break
		}
	}
	next := (cur + delta) % n
	if next < 0 {
		next += n
	}
	s.state.SelectedEmail = s.state.Accounts[next].Email
	s.saveLocked()
	return s.state.SelectedEmail
}

func (s *Store) RenameAccount(email, label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	label = strings.TrimSpace(label)
	for i := range s.state.Accounts {
		if strings.EqualFold(s.state.Accounts[i].Email, email) {
			if label == "" {
				s.state.Accounts[i].Label = defaultLabelFromEmail(s.state.Accounts[i].Email)
			} else {
				s.state.Accounts[i].Label = label
			}
			s.saveLocked()
			return
		}
	}
}

func (s *Store) RemoveAccount(email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	filtered := make([]AccountProfile, 0, len(s.state.Accounts))
	for _, acc := range s.state.Accounts {
		if !strings.EqualFold(acc.Email, email) {
			filtered = append(filtered, acc)
		}
	}
	s.state.Accounts = filtered
	if strings.EqualFold(s.state.SelectedEmail, email) {
		if len(filtered) > 0 {
			s.state.SelectedEmail = filtered[0].Email
		} else {
			s.state.SelectedEmail = ""
		}
	}
	s.saveLocked()
}

func defaultLabelFromEmail(email string) string {
	parts := strings.Split(email, "@")
	if len(parts) > 0 && parts[0] != "" {
		return parts[0]
	}
	return email
}
