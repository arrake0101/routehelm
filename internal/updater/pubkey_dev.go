//go:build !release

package updater

import (
	"os"
	"strings"
)

func overridePubKeyEnv() string {
	return strings.TrimSpace(os.Getenv("ROUTEHELM_UPDATER_PUBKEY"))
}
