package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justin06lee/hollow/api"
)

// hollowAt is a stand-in host: it says hello under a name and takes one token.
func hollowAt(t *testing.T, name, token string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/hello" {
			_ = json.NewEncoder(w).Encode(api.Hello{Hollow: "test", Name: name})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(api.Error{Error: "missing or wrong token"})
			return
		}
		_ = json.NewEncoder(w).Encode([]api.Image{})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func deadURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	return url
}

func TestReachableAsksAHostWithOneAddress(t *testing.T) {
	c := New(deadURL(t), "tok")
	if got, err := c.Reachable(context.Background()); err == nil {
		t.Fatalf("a host that is not there was reported reachable at %s", got)
	}
	up := hollowAt(t, "box", "tok")
	c = New(up.URL, "tok")
	got, err := c.Reachable(context.Background())
	if err != nil || got != up.URL {
		t.Fatalf("Reachable = %q, %v", got, err)
	}
}

func TestReachableAsksAgain(t *testing.T) {
	up := hollowAt(t, "box", "tok")
	c := New(up.URL, "tok")
	if _, err := c.Reachable(context.Background()); err != nil {
		t.Fatal(err)
	}
	up.Close()
	if got, err := c.Reachable(context.Background()); err == nil {
		t.Fatalf("a host that went away was still reported reachable at %s", got)
	}
}

func TestAHostFiledUnderAnotherNameIsFound(t *testing.T) {
	up := hollowAt(t, "charizard", "tok")
	c := NewMulti([]string{deadURL(t), up.URL}, "tok")
	c.Name = "my-mac"
	got, err := c.Base(context.Background())
	if err != nil || got != up.URL {
		t.Fatalf("Base = %q, %v", got, err)
	}
}

func TestAnotherHollowAtAnAddressIsPassedOver(t *testing.T) {
	other := hollowAt(t, "box", "someone-else")
	mine := hollowAt(t, "box", "tok")
	c := NewMulti([]string{other.URL, mine.URL}, "tok")
	got, err := c.Base(context.Background())
	if err != nil || got != mine.URL {
		t.Fatalf("Base = %q, %v", got, err)
	}
}

func TestARefusedTokenIsSaidSo(t *testing.T) {
	other := hollowAt(t, "box", "someone-else")
	c := NewMulti([]string{other.URL, deadURL(t)}, "tok")
	_, err := c.Base(context.Background())
	if err == nil || !strings.Contains(err.Error(), "refuses the token") {
		t.Fatalf("err = %v", err)
	}
}
