package memory

import (
	"strings"
	"testing"
)

func TestRedactSecretsAndExemptCommitHash(t *testing.T) {
	commit := "0123456789abcdef0123456789abcdef01234567"
	highEnt := "aZ9kLmP2qR7vX4nB8wC1yF6tH3jK5sD0eG"
	raw := "\x1b[31mError\x1b[0m\n" +
		"Authorization: Bearer super_secret_token_value\n" +
		"key1=sk-ant-api03-abcdefghijklmno\n" +
		"key2=AIzaSyDummyKey1234567890abcdefgh\n" +
		"gh=ghp_1234567890abcdef12345678\n" +
		"DB_PASSWORD=mysecretpass\n" +
		"https://alice:secretpass@example.com/repo\n" +
		"-----BEGIN RSA PRIVATE KEY-----\nMIIBOgIBAAJBALeaks\n-----END RSA PRIVATE KEY-----\n" +
		"commit=" + commit + "\n" +
		"random=" + highEnt

	out := Redact(raw)
	for _, secret := range []string{
		"\x1b[31m",
		"super_secret_token_value",
		"sk-ant-api03-abcdefghijklmno",
		"AIzaSyDummyKey1234567890abcdefgh",
		"ghp_1234567890abcdef12345678",
		"mysecretpass",
		"secretpass",
		"MIIBOgIBAAJBALeaks",
		highEnt,
	} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked in redacted output:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, commit) {
		t.Fatalf("expected 40-hex commit hash preserved, got:\n%s", out)
	}
}

func TestRedactSensitivePaths(t *testing.T) {
	if !IsSensitivePath(".env.local") || !IsSensitivePath("/tmp/id_ed25519") || !IsSensitivePath("certs/server.key") {
		t.Fatal("expected sensitive paths detected")
	}
	if got := RedactCommandOutput("cat .env.production", "DB_PASS=1234"); got != "[output disembunyikan: file sensitif]" {
		t.Fatalf("unexpected sensitive output: %q", got)
	}
}
