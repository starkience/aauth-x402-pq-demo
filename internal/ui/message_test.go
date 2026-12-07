package ui

import (
	"context"
	"strings"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

func header(p *HTTPPart, name string) (string, bool) {
	if p == nil {
		return "", false
	}
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value, true
		}
	}
	return "", false
}

// Each step that sends an HTTP message carries it whole, as it went over
// the wire: request line, headers, and the response.
func TestStepMessages(t *testing.T) {
	steps := trackRun(t, func(context.Context, demo.Purchase) (bool, string) { return true, "" }, aauth.AlgMLDSA65, aauth.AlgMLDSA65)
	get := func(n int) Step {
		s, ok := lastOf(steps, n)
		if !ok || s.Message == nil {
			t.Fatalf("step %d: no message", n)
		}
		return s
	}

	s1 := get(1)
	if s1.Message.Response == nil || !strings.Contains(s1.Message.Response.Body, "agent_token") {
		t.Errorf("step 1: response body lacks the agent token: %+v", s1.Message.Response)
	}

	s2 := get(2)
	if r := s2.Message.Request; r == nil || !strings.HasPrefix(r.Line, "GET ") || !strings.HasSuffix(r.Line, " HTTP/1.1") {
		t.Errorf("step 2 request line: %+v", r)
	}
	if _, ok := header(s2.Message.Request, "Signature-Key"); !ok {
		t.Error("step 2: request lacks Signature-Key")
	}
	if _, ok := header(s2.Message.Request, "Signature"); !ok {
		t.Error("step 2: request lacks Signature")
	}
	if got := s2.Message.Response.Line; got != "HTTP/1.1 401 Unauthorized" {
		t.Errorf("step 2 response line %q", got)
	}

	s4 := get(4)
	if got := s4.Message.Response.Line; got != "HTTP/1.1 402 Payment Required" {
		t.Errorf("step 4 response line %q", got)
	}
	for _, h := range []string{"PAYMENT-REQUIRED", "AAuth-Requirement"} {
		if _, ok := header(s4.Message.Response, h); !ok {
			t.Errorf("step 4: response lacks %s", h)
		}
	}

	s6 := get(6)
	if !strings.Contains(s6.Message.Response.Body, "eyJ") {
		t.Errorf("step 6: response body lacks the auth token")
	}

	s8 := get(8)
	if v, ok := header(s8.Message.Request, "PAYMENT-SIGNATURE"); !ok || v == "" {
		t.Error("step 8: request lacks PAYMENT-SIGNATURE")
	}
	if _, ok := header(s8.Message.Response, "PAYMENT-RESPONSE"); !ok {
		t.Error("step 8: response lacks PAYMENT-RESPONSE")
	}

	s10 := get(10)
	if s10.Message.Request != nil || s10.Message.Response == nil || s10.Message.Response.Line != "HTTP/1.1 200 OK" {
		t.Errorf("step 10: want the seller's 200 response only, got %+v", s10.Message)
	}
	for _, n := range []int{5, 7, 9} {
		if s, _ := lastOf(steps, n); s.Message != nil {
			t.Errorf("step %d sends no HTTP message but has one", n)
		}
	}
}
