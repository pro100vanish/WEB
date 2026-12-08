package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"webapp/internal/domain"
)

// JWTManager выпускает и проверяет токены JWT с подписью HS256 (HMAC-SHA256).
// Токен stateless: сервер ничего не хранит, всё нужное лежит в самом токене
// и защищено подписью, которую можно создать только зная секрет.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time // подменяется в тестах
}

func NewJWTManager(secret string, ttl time.Duration) *JWTManager {
	return &JWTManager{secret: []byte(secret), ttl: ttl, now: time.Now}
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

type jwtClaims struct {
	Sub string `json:"sub"` // id пользователя
	Iat int64  `json:"iat"` // когда выпущен
	Exp int64  `json:"exp"` // когда истекает
}

var b64 = base64.RawURLEncoding

// Issue создаёт токен для пользователя и возвращает момент его истечения.
func (m *JWTManager) Issue(userID int64) (string, time.Time, error) {
	now := m.now().UTC()
	exp := now.Add(m.ttl)

	header, err := json.Marshal(jwtHeader{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", time.Time{}, err
	}
	claims, err := json.Marshal(jwtClaims{Sub: strconv.FormatInt(userID, 10), Iat: now.Unix(), Exp: exp.Unix()})
	if err != nil {
		return "", time.Time{}, err
	}

	signingInput := b64.EncodeToString(header) + "." + b64.EncodeToString(claims)
	return signingInput + "." + b64.EncodeToString(m.sign(signingInput)), exp, nil
}

// Parse проверяет подпись и срок действия и возвращает id пользователя.
// Ошибки: domain.ErrTokenExpired или domain.ErrInvalidToken.
func (m *JWTManager) Parse(token string) (int64, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, domain.ErrInvalidToken
	}

	// 1. Сначала подпись: до её проверки содержимому токена доверять нельзя.
	sig, err := b64.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, m.sign(parts[0]+"."+parts[1])) {
		return 0, domain.ErrInvalidToken
	}

	// 2. Алгоритм жёстко HS256: токены с alg "none" и другими отвергаются.
	var header jwtHeader
	if raw, err := b64.DecodeString(parts[0]); err != nil || json.Unmarshal(raw, &header) != nil || header.Alg != "HS256" {
		return 0, domain.ErrInvalidToken
	}

	// 3. Содержимое.
	var claims jwtClaims
	if raw, err := b64.DecodeString(parts[1]); err != nil || json.Unmarshal(raw, &claims) != nil {
		return 0, domain.ErrInvalidToken
	}
	if !m.now().Before(time.Unix(claims.Exp, 0)) {
		return 0, domain.ErrTokenExpired
	}
	id, err := strconv.ParseInt(claims.Sub, 10, 64)
	if err != nil || id <= 0 {
		return 0, domain.ErrInvalidToken
	}
	return id, nil
}

func (m *JWTManager) sign(input string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(input))
	return mac.Sum(nil)
}
