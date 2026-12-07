package memory

import (
	"math"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const redactionMask = "[REDACTED]"

var (
	rePrivateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reAuthHeader      = regexp.MustCompile(`(?im)^(authorization\s*:\s*)[^\r\n]+`)
	reBearerToken     = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	reKnownKeys       = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{12,}|sk-[A-Za-z0-9_-]{16,}|AIza[0-9A-Za-z_-]{20,}|(?:ghp|gho|github_pat)_[A-Za-z0-9_]{16,}|xox[abp]-[A-Za-z0-9-]{12,}|AKIA[0-9A-Z]{16})\b`)
	reURLCreds        = regexp.MustCompile(`(https?|ftp|postgres|postgresql|mysql|redis|mongodb|amqp|ssh)://([^/\s:@]+):([^/\s@]+)@`)
	reEnvAssign       = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:SECRET|TOKEN|PASSWORD|PASSWD|API_KEY|PRIVATE)[A-Z0-9_]*)=("[^"]*"|'[^']*'|[^\s,;]+)`)
	reJSONAssign      = regexp.MustCompile(`(?i)("[a-z0-9_-]*(?:secret|token|password|passwd|api_key|private)[a-z0-9_-]*"\s*:\s*)"([^"]+)"`)
	reTokenCandidate  = regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`)
	reHex40           = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

// Redact strips ANSI sequences and replaces secrets, credentials, and high-entropy tokens.
func Redact(s string) string {
	if s == "" {
		return ""
	}
	out := ansi.Strip(s)
	low := strings.ToLower(out)
	if strings.Contains(out, "-----BEGIN ") {
		out = rePrivateKeyBlock.ReplaceAllString(out, redactionMask)
	}
	if strings.Contains(low, "authorization") {
		out = reAuthHeader.ReplaceAllString(out, "${1}"+redactionMask)
	}
	if strings.Contains(low, "bearer ") {
		out = reBearerToken.ReplaceAllString(out, "Bearer "+redactionMask)
	}
	if strings.Contains(out, "sk-") || strings.Contains(out, "AIza") || strings.Contains(out, "gh") || strings.Contains(out, "xox") || strings.Contains(out, "AKIA") {
		out = reKnownKeys.ReplaceAllString(out, redactionMask)
	}
	if strings.Contains(out, "://") {
		out = reURLCreds.ReplaceAllString(out, "${1}://"+redactionMask+":"+redactionMask+"@")
	}
	if strings.Contains(out, "=") && (strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || strings.Contains(low, "passwd") || strings.Contains(low, "api_key") || strings.Contains(low, "private")) {
		out = reEnvAssign.ReplaceAllString(out, "${1}="+redactionMask)
	}
	if strings.Contains(out, ":") && (strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || strings.Contains(low, "passwd") || strings.Contains(low, "api_key") || strings.Contains(low, "private")) {
		out = reJSONAssign.ReplaceAllString(out, `${1}"`+redactionMask+`"`)
	}

	if len(out) >= 32 {
		out = reTokenCandidate.ReplaceAllStringFunc(out, func(tok string) string {
			if reHex40.MatchString(tok) {
				return tok
			}
			if shannonEntropy(tok) >= 4.0 {
				return redactionMask
			}
			return tok
		})
	}
	return out
}

func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	n := float64(len(s))
	var ent float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		ent -= p * math.Log2(p)
	}
	return ent
}

// IsSensitivePath reports whether p points to a credential/secret file such as .env or private keys.
func IsSensitivePath(p string) bool {
	cleaned := strings.TrimSpace(strings.Trim(p, `"'`))
	if cleaned == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(cleaned))
	low := strings.ToLower(cleaned)
	if strings.HasPrefix(base, ".env") {
		return true
	}
	if strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") {
		return true
	}
	if strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") {
		return true
	}
	if strings.Contains(low, "credentials") {
		return true
	}
	return false
}

// RedactCommandOutput hides entire output when command touches sensitive files; otherwise runs Redact.
func RedactCommandOutput(cmd, out string) string {
	for _, field := range strings.Fields(cmd) {
		tok := strings.Trim(field, `"'(),;`)
		if IsSensitivePath(tok) {
			return "[output disembunyikan: file sensitif]"
		}
	}
	return Redact(out)
}
