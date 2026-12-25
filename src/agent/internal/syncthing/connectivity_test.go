package syncthing

import "testing"

func TestConnectivity(t *testing.T) {
	failure := "unreachable"
	bad := discoveryHealth{Error: &failure}
	for _, tc := range []struct {
		count    int
		complete bool
		hint     string
		checks   map[string]discoveryHealth
		want     string
	}{
		{0, true, "online", nil, "offline"},
		{0, false, "", nil, "unknown"},
		{1, true, "offline", nil, "offline"},
		{1, true, "limited", nil, "limited"},
		{1, true, "online", nil, "online"},
		{1, true, "", map[string]discoveryHealth{"local": {}, "global@https://a": bad}, "unknown"},
		{1, true, "", map[string]discoveryHealth{"https://a": bad, "https://b": bad}, "limited"},
		{1, true, "", map[string]discoveryHealth{"https://a": bad, "https://b": {}}, "online"},
	} {
		if got := classifyNetwork(tc.count, tc.complete, tc.hint, tc.checks); got != tc.want {
			t.Errorf("got %s want %s", got, tc.want)
		}
	}
	_, state := localNetwork(nil)
	t.Logf("system hint %q, node %q", connectivityHint(), state)
}
