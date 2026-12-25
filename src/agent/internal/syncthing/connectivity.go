package syncthing

import "strings"

type discoveryHealth struct{ Error *string }

// Only expose the classification. Discovery URLs and errors stay local.
func localNetwork(discovery map[string]discoveryHealth) ([]networkInterface, string) {
	interfaces, complete := localInterfaces()
	return interfaces, classifyNetwork(len(interfaces), complete, connectivityHint(), discovery)
}

func classifyNetwork(count int, complete bool, hint string, discovery map[string]discoveryHealth) string {
	if count == 0 && complete {
		return "offline"
	}
	if hint != "" {
		return hint
	}
	if count == 0 {
		return "unknown"
	}
	// On hosts without an OS hint use the engine's existing global discovery
	// checks. Local multicast and a failure of only one server prove nothing.
	failed := 0
	for name, health := range discovery {
		if !strings.Contains(name, "https://") {
			continue
		}
		if health.Error == nil {
			return "online"
		}
		failed++
	}
	if failed >= 2 {
		return "limited"
	}
	return "unknown"
}
