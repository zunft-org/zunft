package config

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestWithFiles(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := withFiles([]string{"ZUNFT_OIDC_CLIENT_SECRET_FILE=" + secret, "OTHER_FILE=/nope"})
	if err != nil {
		t.Fatal(err)
	}
	if got["ZUNFT_OIDC_CLIENT_SECRET"] != "s3cret" {
		t.Errorf("secret from file = %q, want %q", got["ZUNFT_OIDC_CLIENT_SECRET"], "s3cret")
	}
	if _, ok := got["OTHER"]; ok {
		t.Error("variables without the ZUNFT_ prefix must not be read from files")
	}

	if _, err := withFiles([]string{"ZUNFT_X=1", "ZUNFT_X_FILE=" + secret}); err == nil {
		t.Error("setting both ZUNFT_X and ZUNFT_X_FILE must be an error")
	}
}

func TestLoad(t *testing.T) {
	t.Setenv("ZUNFT_BASE_URL", "https://zunft.example.com/")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://zunft.example.com" {
		t.Errorf("BaseURL = %q, trailing slash should be trimmed", cfg.BaseURL)
	}
	if !*cfg.CookieSecure {
		t.Error("cookies must be secure behind https")
	}
	if err := cfg.RequireOIDC(); err == nil {
		t.Error("RequireOIDC must fail without issuer and client ID")
	}

	t.Setenv("ZUNFT_MEMORY_CORROBORATION", "0")
	if _, err := Load(); err == nil {
		t.Error("ZUNFT_MEMORY_CORROBORATION below 1 must be rejected")
	}
	t.Setenv("ZUNFT_MEMORY_CORROBORATION", "2")

	t.Setenv("ZUNFT_BASE_URL", "not a url")
	if _, err := Load(); err == nil {
		t.Error("an invalid base URL must be rejected")
	}
}

// ZUNFT_MEMORY_MIN_SCORE gates memory search by relevance (D132): its default and its 0..1
// bounds are part of the contract.
func TestMemoryMinScore(t *testing.T) {
	cfg, err := Load()
	if err != nil || cfg.MemoryMinScore != 0.4 {
		t.Fatalf("unset = %v, %v; want the calibrated default 0.4", cfg.MemoryMinScore, err)
	}
	for _, want := range []float64{0, 0.7, 1} {
		t.Setenv("ZUNFT_MEMORY_MIN_SCORE", strconv.FormatFloat(want, 'f', -1, 64))
		if cfg, err := Load(); err != nil || cfg.MemoryMinScore != want {
			t.Errorf("%v = %v, %v", want, cfg.MemoryMinScore, err)
		}
	}
	for _, bad := range []string{"-0.1", "1.5", "not-a-number"} {
		t.Setenv("ZUNFT_MEMORY_MIN_SCORE", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

// ZUNFT_LLM_EMBEDDING_DIMS is the dimension of the memory column's vectors: its default (1024)
// and its lower bound are part of the contract, since a mismatch with the embedding model
// breaks every memory write.
func TestEmbeddingDims(t *testing.T) {
	cfg, err := Load()
	if err != nil || cfg.LLMEmbeddingDims != 1024 {
		t.Fatalf("unset = %d, %v; want the default 1024", cfg.LLMEmbeddingDims, err)
	}
	for _, want := range []int{1, 768, 4096} {
		t.Setenv("ZUNFT_LLM_EMBEDDING_DIMS", strconv.Itoa(want))
		if cfg, err := Load(); err != nil || cfg.LLMEmbeddingDims != want {
			t.Errorf("%v = %d, %v", want, cfg.LLMEmbeddingDims, err)
		}
	}
	for _, bad := range []string{"0", "-1", "not-a-number"} {
		t.Setenv("ZUNFT_LLM_EMBEDDING_DIMS", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestDependencyCommandList(t *testing.T) {
	if got := (Config{}).DependencyCommandList(); !slices.Equal(got, DefaultDependencyCommands) {
		t.Errorf("unset = %q, want the defaults", got)
	}
	if got := (Config{DependencyCommands: " none\n"}).DependencyCommandList(); len(got) != 0 {
		t.Errorf("none = %q", got)
	}
	got := Config{DependencyCommands: "go mod download\n\n# Rust\n  cargo fetch \ngo mod download\n"}.DependencyCommandList()
	if want := []string{"go mod download", "cargo fetch"}; !slices.Equal(got, want) {
		t.Errorf("a list = %q, want %q", got, want)
	}
}

// An approved command needs no person whatever its files hold when the deployment says so (D120).
func TestDependencyApproveAnyFiles(t *testing.T) {
	if cfg, err := Load(); err != nil || cfg.DependencyApproveAnyFiles {
		t.Fatalf("unset = %v, %v; want false", cfg.DependencyApproveAnyFiles, err)
	}
	t.Setenv("ZUNFT_DEPENDENCY_APPROVE_ANY_FILES", "true")
	if cfg, err := Load(); err != nil || !cfg.DependencyApproveAnyFiles {
		t.Errorf("on = %v, %v; want true", cfg.DependencyApproveAnyFiles, err)
	}
	t.Setenv("ZUNFT_DEPENDENCY_APPROVE_ANY_FILES", "false")
	if cfg, err := Load(); err != nil || cfg.DependencyApproveAnyFiles {
		t.Errorf("off = %v, %v; want false", cfg.DependencyApproveAnyFiles, err)
	}
}

// A person opens the pull requests for Zunft's changes unless the App is told to (D124).
func TestGitHubPullAuthor(t *testing.T) {
	cfg, err := Load()
	if err != nil || cfg.GitHubPullAuthor != "person" {
		t.Fatalf("unset = %q, %v; want person", cfg.GitHubPullAuthor, err)
	}
	t.Setenv("ZUNFT_GITHUB_PULL_AUTHOR", "app")
	if cfg, err := Load(); err != nil || cfg.GitHubPullAuthor != "app" {
		t.Errorf("app = %q, %v", cfg.GitHubPullAuthor, err)
	}
	t.Setenv("ZUNFT_GITHUB_PULL_AUTHOR", "bot")
	if _, err := Load(); err == nil {
		t.Error("a value other than person or app must be rejected")
	}
}

// The cooperating tools' identities are a comma-separated list, as the Helm chart joins them
// (D153): each entry matches a commit's author login, email or name.
func TestGitHubToolLogins(t *testing.T) {
	if cfg, err := Load(); err != nil || len(cfg.GitHubToolLogins) != 0 {
		t.Fatalf("unset = %v, %v; want none", cfg.GitHubToolLogins, err)
	}
	t.Setenv("ZUNFT_GITHUB_TOOL_LOGINS", "artifactsync[bot],pathfinder")
	cfg, err := Load()
	if err != nil || !slices.Equal(cfg.GitHubToolLogins, []string{"artifactsync[bot]", "pathfinder"}) {
		t.Errorf("listed = %v, %v", cfg.GitHubToolLogins, err)
	}
}

// The runs' limits have their defaults here only: the agents take what they are given, so a
// limit of 0 is refused where it is read, and not replaced by a second default further down.
func TestRunLimits(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SummaryTimeout <= 0 || cfg.AuditTimeout <= 0 || cfg.CompactorTimeout <= 0 || cfg.RunQATimeout <= 0 || cfg.RunEngineerTimeout <= 0 || cfg.RunArchitectTimeout <= 0 {
		t.Errorf("a time limit has no default: %+v", cfg)
	}
	if cfg.ReviewMaxParts < 1 || cfg.ReviewParallel < 1 || cfg.ReviewTokenBudget < 1 || cfg.RunTokenBudget < 1 {
		t.Errorf("a review limit has no default: %+v", cfg)
	}
	for _, name := range []string{
		"ZUNFT_RUN_QA_TIMEOUT", "ZUNFT_RUN_ENGINEER_TIMEOUT", "ZUNFT_RUN_ARCHITECT_TIMEOUT", "ZUNFT_SUMMARY_TIMEOUT", "ZUNFT_AUDIT_TIMEOUT",
		"ZUNFT_COMPACTOR_TIMEOUT", "ZUNFT_RUN_TOKEN_BUDGET", "ZUNFT_REVIEW_TOKEN_BUDGET", "ZUNFT_REVIEW_MAX_PARTS", "ZUNFT_REVIEW_PARALLEL",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "0")
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=0: %v", name, err)
			}
		})
	}
	// A budget of its own is optional for an agent: 0 means what every run gets.
	t.Setenv("ZUNFT_SUMMARY_TOKEN_BUDGET", "0")
	if _, err := Load(); err != nil {
		t.Errorf("ZUNFT_SUMMARY_TOKEN_BUDGET=0: %v", err)
	}
}
