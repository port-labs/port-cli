package factory

import "testing"

func TestHomeURL(t *testing.T) {
	for _, tt := range []struct{ apiURL, orgID, want string }{
		{"https://api.port.io/v1", "", "https://app.port.io/factory"},
		{"https://api.us.getport.io/v1/", "org_1234567890abcdef", "https://app.us.getport.io/org_1234567890abcdef/factory"},
		{"https://api.getport.io/v1", "../evil", "https://app.getport.io/..%2Fevil/factory"},
	} {
		if got := HomeURL(tt.apiURL, tt.orgID); got != tt.want {
			t.Errorf("HomeURL(%q, %q) = %q, want %q", tt.apiURL, tt.orgID, got, tt.want)
		}
	}
}
