package xscrape

import (
	"context"
	"errors"
	"testing"

	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

// "My likes" works for a primary account that was never checked: its twid cookie gives
// the user ID even though no screen name is stored.
func TestLikesTargetUsesTheTwidCookieOfAnUncheckedAccount(t *testing.T) {
	ctx := context.Background()
	noLookup := func(context.Context, string) (xapi.User, error) { return xapi.User{}, errors.New("unexpected lookup") }

	unchecked := storage.XAccount{ExtraCookies: `{"twid":"u%3D12345"}`}
	if user, err := likesTarget(ctx, unchecked, xapi.User{}, noLookup); err != nil || user.ID != "12345" {
		t.Fatalf("unchecked account = %+v, %v; want ID 12345", user, err)
	}

	asked := xapi.User{ID: "777", ScreenName: "bob"}
	if user, err := likesTarget(ctx, unchecked, asked, noLookup); err != nil || user.ID != "777" {
		t.Fatalf("named user = %+v, %v; want the user asked for", user, err)
	}

	named := storage.XAccount{ScreenName: "alice"}
	lookup := func(_ context.Context, input string) (xapi.User, error) {
		return xapi.User{ID: "42", ScreenName: input}, nil
	}
	if user, err := likesTarget(ctx, named, xapi.User{}, lookup); err != nil || user.ID != "42" {
		t.Fatalf("checked account without twid = %+v, %v; want the looked-up ID", user, err)
	}

	if user, err := likesTarget(ctx, storage.XAccount{}, xapi.User{}, noLookup); err != nil || user.ID != "" {
		t.Fatalf("account with nothing to go on = %+v, %v; want no ID", user, err)
	}
}
