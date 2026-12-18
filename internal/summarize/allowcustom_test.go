package summarize

import (
	"os"
	"testing"
)

// Tests run fake summarizer scripts, which the default rule refuses
// (#56). Tests of that rule clear the variable with t.Setenv.
func TestMain(m *testing.M) {
	os.Setenv("COAL_ALLOW_CUSTOM_SUMMARIZER", "1")
	os.Exit(m.Run())
}
