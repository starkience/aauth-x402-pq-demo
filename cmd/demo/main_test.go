package main

import "testing"

func TestFacilitatorChoice(t *testing.T) {
	cases := []struct {
		in       string
		wantURL  string
		wantSelf bool
		wantErr  bool
	}{
		{in: "self", wantSelf: true},
		{in: "", wantSelf: true},
		{in: "hosted", wantURL: "https://x402.org/facilitator"},
		{in: "https://facilitator.example/x402/", wantURL: "https://facilitator.example/x402"},
		{in: "http://facilitator.example", wantErr: true},
		{in: "x402.org/facilitator", wantErr: true},
	}
	for _, c := range cases {
		url, self, err := facilitatorChoice(c.in)
		if (err != nil) != c.wantErr {
			t.Fatalf("%q: err = %v, want error %v", c.in, err, c.wantErr)
		}
		if err != nil {
			continue
		}
		if url != c.wantURL || self != c.wantSelf {
			t.Fatalf("%q: got (%q, %v), want (%q, %v)", c.in, url, self, c.wantURL, c.wantSelf)
		}
	}
}
