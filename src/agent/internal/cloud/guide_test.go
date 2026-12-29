package cloud

import (
	"errors"
	"strings"
	"testing"
)

func TestGuideOpensOnlySetupPages(t *testing.T) {
	old := browserLaunch
	t.Cleanup(func() { browserLaunch = old })
	var opened string
	browserLaunch = func(link string) error { opened = link; return nil }
	s := &Service{}
	for id, want := range map[string]string{
		"google-personal":  "https://console.cloud.google.com/auth/overview/personal",
		"google-drive-api": "https://console.cloud.google.com/flows/enableapi?apiid=drive.googleapis.com",
		"google-clients":   "https://console.cloud.google.com/auth/clients",
		"dropbox-create":   "https://www.dropbox.com/developers/apps/create",
		"dropbox-apps":     "https://www.dropbox.com/developers/apps",
	} {
		ok, err := s.Command(Request{Action: "open_guide", ID: id, URL: "https://example.invalid/", ClientSecret: "test-secret"})
		if ok != true || err != nil || opened != want {
			t.Fatalf("wrong setup target for %s", id)
		}
	}
	opened = ""
	for _, id := range []string{"", "https://example.invalid", "dropbox-apps?extra=1", "file:///test"} {
		if _, err := s.Command(Request{Action: "open_guide", ID: id}); err == nil || opened != "" {
			t.Fatal("unexpected launch for unknown guide")
		}
	}
	browserLaunch = func(string) error { return errors.New("private details") }
	_, err := s.Command(Request{Action: "open_guide", ID: "google-personal"})
	if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "https://console.cloud.google.com/auth/overview/personal") {
		t.Fatal("expected a safe, copyable fallback URL")
	}
}
