//go:build !javerttest

package owner

import "testing"

// TestNoStandIn makes sure that an ordinary Javert cannot be told to skip the
// question.
func TestNoStandIn(t *testing.T) {
	t.Setenv("JAVERT_TEST_OWNER", "yes")
	if standIn != nil || replacement(t.Context()) != nil {
		t.Error("something answers in place of the user")
	}
}
