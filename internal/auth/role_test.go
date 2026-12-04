package auth

import (
	"testing"

	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

// An unset role (the zero value, also what GetUserRole returns with an error)
// must not be admin or user: it grants nothing.
func TestZeroRoleIsNone(t *testing.T) {
	var r authV1.Role
	if r != authV1.Role_none || r == authV1.Role_admin || r == authV1.Role_user {
		t.Fatalf("zero role = %v, want none", r)
	}
}
