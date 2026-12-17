package webpush

import "testing"

func TestEndpointAllowed(t *testing.T) {
	tests := []struct {
		endpoint string
		want     bool
	}{
		{"https://web.push.apple.com/QGf3", true},
		{"https://push.apple.com/x", true},
		{"https://WEB.PUSH.APPLE.COM/x", true},
		{"https://fcm.googleapis.com/fcm/send/x", true},
		{"https://updates.push.services.mozilla.com/wpush/v2/x", true},
		{"https://wns2-par02p.notify.windows.com/w/?token=x", true},
		{"https://web.push.apple.com:443/x", true},
		{"http://web.push.apple.com/x", false},
		{"https://push.apple.com.evil.example/x", false},
		{"https://evilpush.apple.com/x", false},
		{"https://user@web.push.apple.com/x", false},
		{"https://web.push.apple.com:8443/x", false},
		{"https://127.0.0.1/x", false},
		{"https://localhost/x", false},
		{"https://169.254.169.254/latest", false},
		{"https://web.push.apple.com./x", false},
		{"", false},
		{"not a url", false},
		// Beyond the brief: userinfo that only looks empty, a backslash that
		// some parsers read as the end of the host, an empty leading label, and
		// a scheme-less host.
		{"https://@web.push.apple.com/x", false},
		{`https://evil.example\@web.push.apple.com/x`, false},
		{"https://..push.apple.com/x", false},
		{"web.push.apple.com/x", false},
	}
	for _, tt := range tests {
		if got := EndpointAllowed(tt.endpoint, DefaultHosts); got != tt.want {
			t.Errorf("EndpointAllowed(%q) = %v, want %v", tt.endpoint, got, tt.want)
		}
	}
}

func TestEndpointAllowed_PortEntry(t *testing.T) {
	hosts := []string{"127.0.0.1:41234"}
	tests := []struct {
		endpoint string
		want     bool
	}{
		{"https://127.0.0.1:41234/p", true},
		{"https://127.0.0.1:41235/p", false},
		{"https://127.0.0.1/p", false},
	}
	for _, tt := range tests {
		if got := EndpointAllowed(tt.endpoint, hosts); got != tt.want {
			t.Errorf("EndpointAllowed(%q) = %v, want %v", tt.endpoint, got, tt.want)
		}
	}
}

func TestEndpointAllowed_NoHostsAllowsNothing(t *testing.T) {
	for _, hosts := range [][]string{nil, {}, {""}, {"."}} {
		if EndpointAllowed("https://web.push.apple.com/x", hosts) {
			t.Errorf("hosts %q allowed an endpoint", hosts)
		}
	}
}

func TestSubject(t *testing.T) {
	tests := []struct{ baseURL, want string }{
		{"https://weaver.example.com/", "https://weaver.example.com"},
		{"http://localhost:5173", "https://localhost:5173"},
		{"", "https://localhost"},
		{"https://weaver.example.com/app/", "https://weaver.example.com/app"},
		{"https://weaver.example.com", "https://weaver.example.com"},
		{"http://weaver.example.com/app", "https://weaver.example.com"},
		{"localhost:5173", "https://localhost"},
		{"HTTPS://Weaver.example/", "https://Weaver.example"},
		{"HTTPS://weaver.example.com/app/", "https://weaver.example.com/app"},
	}
	for _, tt := range tests {
		if got := Subject(tt.baseURL); got != tt.want {
			t.Errorf("Subject(%q) = %q, want %q", tt.baseURL, got, tt.want)
		}
	}
}
