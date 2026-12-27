package middleware

import (
	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web"
)

// WithDB injects one ORM database into each request. The middleware does not
// open, close, or replace the database pool.
func WithDB(db *orm.DB) web.HandlerFunc {
	return func(c *web.Context) {
		if db != nil {
			c.SetDB(db)
		}
		c.Next()
	}
}

// WithRouter injects an ORM read/write router into each request.
func WithRouter(router *orm.Router) web.HandlerFunc {
	return func(c *web.Context) {
		if router != nil {
			c.SetRouter(router)
		}
		c.Next()
	}
}

// WithORM injects both a database and an optional read/write router.
func WithORM(db *orm.DB, router *orm.Router) web.HandlerFunc {
	return func(c *web.Context) {
		if db != nil {
			c.SetDB(db)
		}
		if router != nil {
			c.SetRouter(router)
		}
		c.Next()
	}
}
