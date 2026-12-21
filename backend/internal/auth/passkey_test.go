package auth

import (
	"reflect"
	"testing"
)

func TestPasskeyRelyingParty(t *testing.T) {
	tests := []struct {
		name        string
		frontendURL string
		cors        []string
		override    string
		wantID      string
		wantOrigins []string
		wantErr     bool
	}{
		{
			name:        "host of the web app",
			frontendURL: "https://Toqui.Example.com/",
			wantID:      "toqui.example.com",
			wantOrigins: []string{"https://toqui.example.com"},
		},
		{
			name:        "port is part of the origin, not the id",
			frontendURL: "https://toqui.example.com:8443",
			wantID:      "toqui.example.com",
			wantOrigins: []string{"https://toqui.example.com:8443"},
		},
		{
			name:        "cors list replaces the web app address, keeping only origins under the id",
			frontendURL: "https://toqui.example.com",
			cors:        []string{"https://toqui.example.com", "https://other.example.com", "https://toqui.example.com"},
			wantID:      "toqui.example.com",
			wantOrigins: []string{"https://toqui.example.com"},
		},
		{
			name:        "override to a parent domain admits its subdomains",
			frontendURL: "https://app.example.com",
			cors:        []string{"https://app.example.com", "https://beta.example.com", "https://notexample.com"},
			override:    "Example.com",
			wantID:      "example.com",
			wantOrigins: []string{"https://app.example.com", "https://beta.example.com"},
		},
		{
			name:        "a host that merely ends with the id is not under it",
			frontendURL: "https://example.com",
			cors:        []string{"https://evilexample.com"},
			wantErr:     true,
		},
		{
			name:        "localhost over http is a secure context",
			frontendURL: "http://localhost:3000",
			wantID:      "localhost",
			wantOrigins: []string{"http://localhost:3000"},
		},
		{
			name:        "plain http elsewhere is not",
			frontendURL: "http://toqui.lan",
			wantErr:     true,
		},
		{
			name:        "an IP address cannot be a relying-party id",
			frontendURL: "https://192.168.1.20",
			wantErr:     true,
		},
		{
			name:        "no host",
			frontendURL: "not a url",
			wantErr:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, origins, err := PasskeyRelyingParty(tt.frontendURL, tt.cors, tt.override)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if id != tt.wantID || !reflect.DeepEqual(origins, tt.wantOrigins) {
				t.Errorf("got (%q, %v), want (%q, %v)", id, origins, tt.wantID, tt.wantOrigins)
			}
			if _, err := NewPasskeys(id, origins); err != nil {
				t.Errorf("NewPasskeys rejects the derived relying party: %v", err)
			}
		})
	}
}
