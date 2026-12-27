package companion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

func (s *Service) remember(key string, ttl time.Duration, f func() string) string {
	s.cacheMu.Lock()
	c, ok := s.cache[key]
	s.cacheMu.Unlock()
	if ok && time.Now().Before(c.exp) {
		return c.val
	}
	v := f()
	s.cacheMu.Lock()
	s.cache[key] = cached{v, time.Now().Add(ttl)}
	s.cacheMu.Unlock()
	return v
}

func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Service) forgeGet(token, path string) (int, []byte) {
	req, _ := http.NewRequest(http.MethodGet, s.forge+path, nil)
	req.Header.Set("Authorization", "token "+token)
	res, err := s.client.Do(req)
	if err != nil {
		return 0, nil
	}
	defer res.Body.Close() //nolint:errcheck
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, body
}

// whoami returns the forge user a token belongs to, or "".
func (s *Service) whoami(token string) string {
	if token == "" {
		return ""
	}
	return s.remember("who:"+tokenKey(token), time.Minute, func() string {
		code, body := s.forgeGet(token, "/api/v1/user")
		var u struct {
			Authenticated bool   `json:"authenticated"`
			Username      string `json:"username"`
		}
		if code != http.StatusOK || json.Unmarshal(body, &u) != nil || !u.Authenticated {
			return ""
		}
		return u.Username
	})
}

// canWrite asks the forge whether the token may push to an existing repo.
func (s *Service) canWrite(token, repo string) bool {
	return s.remember("w:"+tokenKey(token)+":"+repo, 30*time.Second, func() string {
		if code, _ := s.forgeGet(token, "/api/v1/repos/"+repo); code != http.StatusOK {
			return ""
		}
		if code, _ := s.forgeGet(token, "/"+repo+".git/info/refs?service=git-receive-pack"); code != http.StatusOK {
			return ""
		}
		return "y"
	}) == "y"
}
