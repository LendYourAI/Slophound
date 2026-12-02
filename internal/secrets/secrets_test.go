package secrets

import (
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

func TestScanDetectsSecretsWithoutEchoingValues(t *testing.T) {
	// Assemble test tokens dynamically to avoid static literal false positives.
	tokGHP := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz123456"
	tokPAT := "github_pat_" + "11AA22BB33CC44DD55EE66FF778899"
	tokAWS := "AKIA" + "1234567890ABCDEF"
	tokPEM := "-----BEGIN RSA " + "PRIVATE KEY-----"
	tokLYA := "lya_at_" + "AbCdEfGhIjKlMnOpQrStUv99"
	tokSlack := "xoxb-" + "1234567890-AbCdEfGhIjKl"
	tokSK := "sk-proj-" + "AbCdEfGhIjKlMnOpQrStUvWx12"
	tokAssign := "SuperSecretTokenValue987654"
	tokSingle := "AnotherSecretValue987654321"
	tokEnv := "EnvSecretValueXyZ9876543210"

	cases := []struct {
		name     string
		line     string
		wantRule string
		secret   string
	}{
		{"github_token", `const gh = "` + tokGHP + `"`, "github-token", tokGHP},
		{"github_pat", `const pat = "` + tokPAT + `"`, "github-pat", tokPAT},
		{"aws_key", `aws_key = "` + tokAWS + `"`, "aws-access-key", tokAWS},
		{"pem_key", tokPEM, "pem-private-key", tokPEM},
		{"lya_token", `token = "` + tokLYA + `"`, "lya-service-token", tokLYA},
		{"slack_token", `slack = "` + tokSlack + `"`, "slack-token", tokSlack},
		{"provider_sk", `openai = "` + tokSK + `"`, "provider-api-key", tokSK},
		{"double_quoted_assignment", `api_key = "` + tokAssign + `"`, "secret-assignment", tokAssign},
		{"single_quoted_assignment", `password: '` + tokSingle + `'`, "secret-assignment", tokSingle},
		{"unquoted_env_assignment", `API_KEY=` + tokEnv, "secret-assignment", tokEnv},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &gitdiff.DiffResult{
				AddedLines: []gitdiff.AddedLine{
					{Path: "src/config.go", Line: 42, Text: tc.line},
				},
			}
			findings := Scan(res)
			if len(findings) != 1 {
				t.Fatalf("expected 1 finding, got %d (%+v)", len(findings), findings)
			}
			f := findings[0]
			if f.RuleID != tc.wantRule {
				t.Fatalf("RuleID = %q, want %q", f.RuleID, tc.wantRule)
			}
			if f.Path != "src/config.go" || f.Line != 42 {
				t.Fatalf("unexpected location: %+v", f)
			}
			if strings.Contains(f.Message, tc.secret) {
				t.Fatalf("finding message leaked secret value: %q", f.Message)
			}
		})
	}
}

func TestScanIgnoresPlaceholdersAndLowEntropy(t *testing.T) {
	res := &gitdiff.DiffResult{
		AddedLines: []gitdiff.AddedLine{
			{Path: "src/example.go", Line: 1, Text: `api_key = "example_placeholder_value_12345"`},
			{Path: "src/example.go", Line: 2, Text: `password = "aaaaaaaaaaaaaaaaaaaaaaaa"`},
			{Path: "src/example.go", Line: 3, Text: `token = "<your_token_goes_here_1234>"`},
			{Path: "src/example.go", Line: 4, Text: `secret_key = "changeme_super_secret_1234"`},
		},
	}
	if findings := Scan(res); len(findings) != 0 {
		t.Fatalf("expected 0 findings for placeholders/low entropy, got %+v", findings)
	}
}

func TestScanDetectsSensitiveFilenames(t *testing.T) {
	res := &gitdiff.DiffResult{
		Entries: []gitdiff.Entry{
			{Status: "A", Path: ".env"},
			{Status: "A", Path: "config/.env.production"},
			{Status: "A", Path: ".env.example"},
			{Status: "D", Path: "old/.env"},
			{Status: "A", Path: "certs/server.pem"},
			{Status: "A", Path: "certs/private.key"},
		},
		TrackedPaths: []string{
			".env",
			".env.example",
			"keys/id_rsa",
			"keys/id_ed25519",
			"keys/id_rsa.pub",
			"old/.env",
		},
	}

	findings := Scan(res)
	flagged := map[string]bool{}
	for _, f := range findings {
		if f.RuleID != "sensitive-file" {
			t.Fatalf("unexpected rule %q in %+v", f.RuleID, f)
		}
		flagged[f.Path] = true
	}

	for _, want := range []string{".env", "config/.env.production", "certs/server.pem", "certs/private.key", "keys/id_rsa", "keys/id_ed25519"} {
		if !flagged[want] {
			t.Errorf("expected sensitive-file finding for %q; got %+v", want, findings)
		}
	}
	for _, safe := range []string{".env.example", "keys/id_rsa.pub", "old/.env"} {
		if flagged[safe] {
			t.Errorf("did not expect sensitive-file finding for %q", safe)
		}
	}
	// Ensure .env isn't duplicated when present in both Entries and TrackedPaths.
	envCount := 0
	for _, f := range findings {
		if f.Path == ".env" {
			envCount++
		}
	}
	if envCount != 1 {
		t.Fatalf("expected .env to be reported once, got %d", envCount)
	}
}
