//go:build !windows

package syncthing

func readReplicaSecret(path string) (string, error) { return "", errRecovery }
func saveReplicaSecret(path, key string) error      { return errRecovery }
