package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const createNoWindow = 0x08000000

var signedInPattern = regexp.MustCompile(`(?i)Signed in as\s+([^\s(]+)(?:\s*\(([^)]+)\))?`)

type AgyClient struct {
	binPath string
	version string
}

func NewAgyClient() *AgyClient {
	c := &AgyClient{}
	c.Discover()
	return c
}

func (c *AgyClient) Discover() bool {
	candidates := []string{}
	if p, err := exec.LookPath("agy"); err == nil && p != "" {
		candidates = append(candidates, p)
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		candidates = append(candidates, filepath.Join(localApp, "agy", "bin", "agy.exe"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "agy.exe"))
	}

	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			c.binPath = cand
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			out, err := c.run(ctx, "--version")
			cancel()
			if err == nil {
				c.version = strings.TrimSpace(out)
			}
			return true
		}
	}
	c.binPath = ""
	c.version = ""
	return false
}

func (c *AgyClient) Installed() bool {
	return c.binPath != ""
}

func (c *AgyClient) BinPath() string {
	return c.binPath
}

func (c *AgyClient) Version() string {
	return c.version
}

func (c *AgyClient) run(ctx context.Context, args ...string) (string, error) {
	if c.binPath == "" {
		if !c.Discover() {
			return "", errors.New("chưa tìm thấy agy CLI trên máy")
		}
	}

	cmd := exec.CommandContext(ctx, c.binPath, args...)
	cmd.Env = agyCommandEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	outStr := strings.TrimSpace(stdout.String())
	errStr := strings.TrimSpace(stderr.String())
	if err != nil {
		if ctx.Err() != nil {
			return outStr, ctx.Err()
		}
		if errStr != "" {
			return outStr, fmt.Errorf("%s", errStr)
		}
		if outStr != "" {
			return outStr, fmt.Errorf("%s", outStr)
		}
		return "", err
	}
	return outStr, nil
}

type AuthStatus struct {
	SignedIn bool
	Email    string
	Method   string
	Raw      string
}

func (c *AgyClient) GetAuthStatus(ctx context.Context) (AuthStatus, error) {
	out, err := c.run(ctx, "login", "--status")
	if err != nil {
		// Exit code 1 means not signed in.
		low := strings.ToLower(err.Error() + " " + out)
		if strings.Contains(low, "not signed in") || strings.Contains(low, "signed out") || strings.Contains(low, "exit status 1") {
			return AuthStatus{SignedIn: false, Raw: out}, nil
		}
		// Sometimes agy writes "Not signed in" to stdout with exit 1
		if out == "" {
			return AuthStatus{SignedIn: false, Raw: err.Error()}, nil
		}
	}

	if m := signedInPattern.FindStringSubmatch(out); len(m) >= 2 {
		method := ""
		if len(m) >= 3 {
			method = strings.TrimSpace(m[2])
		}
		return AuthStatus{
			SignedIn: true,
			Email:    strings.TrimSpace(m[1]),
			Method:   method,
			Raw:      out,
		}, nil
	}

	if err != nil {
		return AuthStatus{SignedIn: false, Raw: out}, err
	}
	return AuthStatus{SignedIn: false, Raw: out}, nil
}

type agyUsagePayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Description string       `json:"description"`
			Groups      []QuotaGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func (c *AgyClient) GetUsage(ctx context.Context) ([]QuotaGroup, error) {
	out, err := c.run(ctx, "usage", "--json")
	if err != nil {
		return nil, fmt.Errorf("không thể đọc quota: %w", err)
	}
	jsonLine := extractJSONObject(out)
	if jsonLine == "" {
		return nil, errors.New("dữ liệu quota trả về không hợp lệ")
	}

	var payload agyUsagePayload
	if err := json.Unmarshal([]byte(jsonLine), &payload); err != nil {
		return nil, fmt.Errorf("lỗi phân tích JSON quota: %w", err)
	}
	if payload.Command.Data.Groups == nil {
		return []QuotaGroup{}, nil
	}
	return payload.Command.Data.Groups, nil
}

type agyCreditsPayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			RemainingCredits int64  `json:"remaining_credits"`
			UpgradeURI       string `json:"upgrade_uri"`
		} `json:"data"`
	} `json:"command"`
}

func (c *AgyClient) GetCredits(ctx context.Context) (CreditsInfo, error) {
	out, err := c.run(ctx, "-p", "/credits", "--output-format", "json")
	if err != nil {
		return CreditsInfo{Available: false}, err
	}
	jsonLine := extractJSONObject(out)
	if jsonLine == "" {
		return CreditsInfo{Available: false}, errors.New("không có dữ liệu JSON credits")
	}
	var payload agyCreditsPayload
	if err := json.Unmarshal([]byte(jsonLine), &payload); err != nil {
		return CreditsInfo{Available: false}, err
	}
	return CreditsInfo{
		Available:        true,
		RemainingCredits: payload.Command.Data.RemainingCredits,
		UpgradeURI:       payload.Command.Data.UpgradeURI,
	}, nil
}

func (c *AgyClient) Logout(ctx context.Context) error {
	_, err := c.run(ctx, "logout")
	return err
}

func (c *AgyClient) Login(ctx context.Context) error {
	_, err := c.run(ctx, "login")
	return err
}

// agyCommandEnv disables agy's detached background self-updater for widget
// subprocesses. On Windows 11 with Windows Terminal as the default terminal,
// that detached updater spawns a grandchild agy.exe that flashes a visible
// terminal window even when the parent agy process runs with CREATE_NO_WINDOW.
// Interactive `agy` sessions outside the widget still auto-update normally.
func agyCommandEnv(base []string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "AGY_CLI_DISABLE_AUTO_UPDATE") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
}

// extractJSONObject locates the JSON payload even if CLI printed warnings before it.
func extractJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return ""
}
