package factory

import "testing"

func TestHomeURL(t *testing.T) {
	for _, tt := range []struct{ apiURL, orgID, want string }{
		{"https://api.getport.io/v1", "", "https://app.getport.io/factory"},
		{"https://api.us.getport.io/v1/", "org_1234567890abcdef", "https://app.us.getport.io/org_1234567890abcdef/factory"},
		{"https://api.getport.io/v1", "../evil", "https://app.getport.io/..%2Fevil/factory"},
	} {
		if got, err := HomeURL(tt.apiURL, tt.orgID); err != nil || got != tt.want {
			t.Errorf("HomeURL(%q, %q) = %q, %v, want %q", tt.apiURL, tt.orgID, got, err, tt.want)
		}
	}
	if got, err := HomeURL("file:///etc/passwd", ""); err == nil {
		t.Errorf("HomeURL of a non-http URL = %q, want an error", got)
	}
}
