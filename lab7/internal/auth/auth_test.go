package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"webapp/internal/domain"
)

// В тестах хватит малого числа итераций: алгоритм тот же, но быстрее.
func testHasher() *PBKDF2Hasher { return &PBKDF2Hasher{Iterations: 1000} }

func TestPassword_HashAndVerify(t *testing.T) {
	h := testHasher()
	enc, err := h.Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "pbkdf2-sha256$1000$") {
		t.Errorf("unexpected format: %s", enc)
	}
	if strings.Contains(enc, "correct horse") {
		t.Error("hash contains the plain password")
	}
	if !h.Verify("correct horse battery staple", enc) {
		t.Error("correct password rejected")
	}
	if h.Verify("correct horse battery stapl", enc) {
		t.Error("wrong password accepted")
	}
	if h.Verify("", enc) {
		t.Error("empty password accepted")
	}
}

func TestPassword_SaltMakesHashesDifferent(t *testing.T) {
	h := testHasher()
	a, _ := h.Hash("same password")
	b, _ := h.Hash("same password")
	if a == b {
		t.Fatal("two hashes of the same password are identical: salt is not random")
	}
	if !h.Verify("same password", a) || !h.Verify("same password", b) {
		t.Fatal("both hashes must verify")
	}
}

func TestPassword_VerifyUsesIterationsFromTheHash(t *testing.T) {
	old, _ := (&PBKDF2Hasher{Iterations: 500}).Hash("secret123")
	// Новый хешер настроен на другое число итераций, но старый хеш по-прежнему проверяется.
	if !testHasher().Verify("secret123", old) {
		t.Fatal("old hash must stay valid after the iteration count changes")
	}
}

func TestPassword_MalformedHashesAreRejectedWithoutPanic(t *testing.T) {
	h := testHasher()
	valid, _ := h.Hash("secret123")
	parts := strings.Split(valid, "$")

	bad := []string{
		"",
		"plaintext",
		"a$b$c",
		"bcrypt$1000$" + parts[2] + "$" + parts[3],
		"pbkdf2-sha256$abc$" + parts[2] + "$" + parts[3],
		"pbkdf2-sha256$0$" + parts[2] + "$" + parts[3],
		"pbkdf2-sha256$-5$" + parts[2] + "$" + parts[3],
		"pbkdf2-sha256$99999999999$" + parts[2] + "$" + parts[3], // выше лимита итераций
		"pbkdf2-sha256$1000$!!!$" + parts[3],
		"pbkdf2-sha256$1000$AAAA$" + parts[3], // слишком короткая соль
		"pbkdf2-sha256$1000$" + parts[2] + "$",
		"pbkdf2-sha256$1000$" + parts[2] + "$" + parts[3] + "$extra",
	}
	for _, enc := range bad {
		if h.Verify("secret123", enc) {
			t.Errorf("malformed hash accepted: %q", enc)
		}
	}
}

func fixedClock(m *JWTManager, at time.Time) { m.now = func() time.Time { return at } }

func TestJWT_RoundTrip(t *testing.T) {
	m := NewJWTManager("0123456789abcdef0123456789abcdef", time.Hour)
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	fixedClock(m, start)

	token, exp, err := m.Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(start.Add(time.Hour)) {
		t.Errorf("exp = %v", exp)
	}
	if strings.Count(token, ".") != 2 {
		t.Fatalf("token must have 3 segments: %s", token)
	}

	id, err := m.Parse(token)
	if err != nil || id != 42 {
		t.Fatalf("Parse = %d, %v", id, err)
	}
}

func TestJWT_Expiry(t *testing.T) {
	m := NewJWTManager("0123456789abcdef0123456789abcdef", time.Hour)
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	fixedClock(m, start)
	token, _, _ := m.Issue(1)

	fixedClock(m, start.Add(time.Hour-time.Second))
	if _, err := m.Parse(token); err != nil {
		t.Errorf("one second before expiry: %v", err)
	}
	fixedClock(m, start.Add(time.Hour))
	if _, err := m.Parse(token); !errors.Is(err, domain.ErrTokenExpired) {
		t.Errorf("at expiry: %v, want ErrTokenExpired", err)
	}
	fixedClock(m, start.Add(24*time.Hour))
	if _, err := m.Parse(token); !errors.Is(err, domain.ErrTokenExpired) {
		t.Errorf("a day later: %v, want ErrTokenExpired", err)
	}
}

func TestJWT_RejectsTamperedAndForeignTokens(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	m := NewJWTManager(secret, time.Hour)
	token, _, _ := m.Issue(1)
	parts := strings.Split(token, ".")

	forgedClaims := b64.EncodeToString([]byte(`{"sub":"2","iat":1,"exp":99999999999}`))

	// токен без подписи с alg=none: классическая атака
	none := b64.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + parts[1] + "."

	// подписан правильным секретом, но с другим алгоритмом в заголовке
	hs512Header := b64.EncodeToString([]byte(`{"alg":"HS512","typ":"JWT"}`))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(hs512Header + "." + parts[1]))
	wrongAlg := hs512Header + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	other, _, _ := NewJWTManager("another-secret-another-secret-123", time.Hour).Issue(1)

	cases := map[string]string{
		"empty":                "",
		"garbage":              "not-a-token",
		"two segments":         parts[0] + "." + parts[1],
		"four segments":        token + ".x",
		"payload replaced":     parts[0] + "." + forgedClaims + "." + parts[2],
		"signature cut":        parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-2],
		"signature empty":      parts[0] + "." + parts[1] + ".",
		"alg none":             none,
		"wrong alg, valid mac": wrongAlg,
		"other secret":         other,
		"bad base64":           "@@@." + parts[1] + "." + parts[2],
	}
	for name, tok := range cases {
		if id, err := m.Parse(tok); !errors.Is(err, domain.ErrInvalidToken) {
			t.Errorf("%s: Parse = %d, %v; want ErrInvalidToken", name, id, err)
		}
	}
}

func TestJWT_RejectsBadSubject(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	m := NewJWTManager(secret, time.Hour)

	for _, sub := range []string{"abc", "0", "-3", ""} {
		header := b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
		claims := b64.EncodeToString([]byte(`{"sub":"` + sub + `","iat":1,"exp":99999999999}`))
		tok := header + "." + claims + "." + b64.EncodeToString(m.sign(header+"."+claims))
		if _, err := m.Parse(tok); !errors.Is(err, domain.ErrInvalidToken) {
			t.Errorf("sub %q: %v, want ErrInvalidToken", sub, err)
		}
	}
}

// Интероперабельность: эталонный токен собран независимо (Python hmac), проверен тут.
func TestJWT_KnownAnswer(t *testing.T) {
	m := NewJWTManager("0123456789abcdef0123456789abcdef", time.Hour)
	fixedClock(m, time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))
	token, _, _ := m.Issue(42)
	if token != knownToken {
		t.Errorf("token differs from the reference implementation:\n got  %s\n want %s", token, knownToken)
	}
}

const knownToken = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiI0MiIsImlhdCI6MTc5NjY0NDgwMCwiZXhwIjoxNzk2NjQ4NDAwfQ.QNXmgBnjVQFTPKtVfhlgqfP7CsOngoPi7etSy8T7Tfw"
