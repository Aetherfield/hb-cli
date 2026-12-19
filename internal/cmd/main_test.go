package cmd

import (
	"os"
	"testing"

	"github.com/zalando/go-keyring"
)

// No test of this package may see the person's own logins: a command run with
// them would act on their real account.
func TestMain(m *testing.M) {
	keyring.MockInit()
	os.Exit(m.Run())
}
