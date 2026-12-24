package identifier_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

func TestQuoteQualifiedName(t *testing.T) {
	for _, tc := range []struct {
		d    dialect.Dialect
		want string
	}{
		{mysql.Dialect{}, "`shop`.`orders_1`.*"},
		{postgres.Dialect{}, `"shop"."orders_1".*`},
	} {
		t.Run(tc.d.Name(), func(t *testing.T) {
			got, err := identifier.Quote(tc.d, "shop.orders_1.*", true)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
			for _, name := range []string{"shop..id", "shop.*.id", "shop.1id", "shop.id DESC", "shop.id;--", "shop.id/* */", "shop.`id`"} {
				got, err := identifier.Quote(tc.d, name, true)
				if got != "" || !errors.Is(err, ormerr.ErrInvalidIdentifier) {
					t.Errorf("Quote(%q) returned %q, %v", name, got, err)
				}
			}
			if got, err := identifier.Quote(tc.d, "shop.*", false); got != "" || !errors.Is(err, ormerr.ErrInvalidIdentifier) {
				t.Errorf("unexpected wildcard result %q, %v", got, err)
			}
		})
	}
}
