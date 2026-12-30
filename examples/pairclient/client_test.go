package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testOrigin = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"

// TestImpostorNeverSeesTheToken pairs with a program that hands out tokens
// but cannot answer the challenge, as one that took over the port could not.
func TestImpostorNeverSeesTheToken(t *testing.T) {
	const secret = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	for name, identity := range map[string]string{
		"wrong proof": `{"proof":"ICFjXqhTaTxVjxQVOQUv24vJ4trA6xA-3ju_FI54HYI"}`,
		"no proof":    `{}`,
		"not JSON":    `hello`,
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.Method+" "+r.URL.Path)
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				if r.Header.Get("Authorization") != "" || strings.Contains(r.URL.String()+string(body), "the-token") {
					t.Errorf("%s got the token", r.URL)
				}
				reply := identity
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusCreated)
					reply = `{"id":"x","token":"the-token","secret":"` + secret + `"}`
				}
				_, err = io.WriteString(w, reply)
				if err != nil {
					t.Error(err)
				}
			}))
			defer fake.Close()
			c, err := newClient("1-AAA-AAA-AAA", testOrigin)
			if err != nil {
				t.Fatal(err)
			}
			c.base = fake.URL + "/api/v1"
			err = c.connect(context.Background(), "1-AAA-AAA-AAA", "Test")
			if err == nil || c.token != "" {
				t.Errorf("connected, with token %q", c.token)
			}
			if name != "not JSON" && !errors.Is(err, errImpostor) {
				t.Errorf("got %v", err)
			}
			if len(asked) != 2 {
				t.Errorf("asked %q", asked)
			}
		})
	}
}

func TestTheCodeSaysThePort(t *testing.T) {
	c, err := newClient(" 10-AAA-AAA-AAA", testOrigin)
	if err != nil || c.port != 47820 || c.base != "http://127.0.0.1:47820/api/v1" {
		t.Errorf("got %+v, %v", c, err)
	}
	for _, bad := range []string{"", "AAA-AAA-AAA", "0-AAA-AAA-AAA", "11-AAA-AAA-AAA", "1", "80@evil.test-AAA"} {
		_, err = newClient(bad, testOrigin)
		if !errors.Is(err, errCode) {
			t.Errorf("code %q: %v", bad, err)
		}
	}
}
