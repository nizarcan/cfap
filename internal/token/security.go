package token

import (
	"encoding/hex"
	"fmt"
)

// securityAddCommand renders the non-interactive `security -i` command used to
// write a generic password without putting the secret in argv.
func securityAddCommand(service, account, secret string) (string, error) {
	if err := validateServiceAndAccount(service, account); err != nil {
		return "", err
	}
	hexSecret := hex.EncodeToString([]byte(secret))
	return fmt.Sprintf("add-generic-password -U -a \"%s\" -s \"%s\" -X \"%s\"\n", account, service, hexSecret), nil
}
