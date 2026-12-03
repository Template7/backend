package audit

import (
	"context"
	"testing"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/t7Error"
)

func TestList_PagesAndValidates(t *testing.T) {
	ctx := context.Background()
	client, _ := dbtest.New(t)
	actor, target := db.NewId(), db.NewId()
	for i := 0; i < 3; i++ {
		if err := client.CreateAuditLog(ctx, Entry(actor, UserStatus, target, map[string]any{"i": i})); err != nil {
			t.Fatal(err)
		}
	}
	s := New(client)

	first, next, err := s.List(ctx, Filter{Limit: 2})
	if err != nil || len(first) != 2 || next == "" {
		t.Fatalf("first page = %d entries, next %q, %v", len(first), next, err)
	}
	rest, next2, err := s.List(ctx, Filter{Cursor: next, Limit: 2})
	if err != nil || len(rest) != 1 || next2 != "" || rest[0].Id >= first[1].Id {
		t.Fatalf("second page = %+v, next %q, %v", rest, next2, err)
	}

	for _, f := range []Filter{{Cursor: "abc"}, {Cursor: "-1"}, {ActorId: "nope"}, {TargetId: "nope"}} {
		_, _, err := s.List(ctx, f)
		if e, ok := t7Error.ToT7Error(err); !ok || e.Code != t7Error.InvalidBody.Code {
			t.Fatalf("%+v: want invalid body, got %v", f, err)
		}
	}
}
