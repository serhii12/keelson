package userbus_test

import (
	"sync"
	"testing"

	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/domain/userbus/stores/userdb"
	"github.com/serhii12/keelson/business/sdk/dbtest"
)

func TestConcurrentFirstSignInsMakeOneUser(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	users := userbus.New(userdb.New(db.Pool))
	id := userbus.Identity{Issuer: "https://idp.test", Subject: "alice", Email: "alice@example.test", Name: "Alice"}

	errs := make([]error, 8)
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			u, _, err := users.SignIn(t.Context(), id)
			errs[i], ids[i] = err, u.ID.String()
		})
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("sign-in %d failed while another created the same user: %v", i, err)
		}
		if ids[i] != ids[0] {
			t.Fatalf("two sign-ins of one person got two users: %s and %s", ids[0], ids[i])
		}
	}
}
