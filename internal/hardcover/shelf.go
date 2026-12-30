package hardcover

import (
	"context"
	"errors"
)

// Only the IDs of books marked Want to Read are needed. The token identifies
// the account, so there is no request for another user's shelf or reviews.
type Shelf map[string]int

func WantToRead(ctx context.Context, token string, account int) (Shelf, error) {
	c := client{url: apiURL, token: omitBearer(token)}
	return c.wantToRead(ctx, account)
}

func (c *client) wantToRead(ctx context.Context, account int) (Shelf, error) {
	const q = `query QuiltShelf($after:Int!) {
        me {id user_books(
          where:{status_id:{_eq:1},id:{_gt:$after}},
          order_by:{id:asc},limit:250
        ){id book_id book {slug}}}
    }`
	after := 0
	out := Shelf{}
	for {
		var result struct {
			Me []struct {
				ID    int
				Books []struct {
					ID     int
					BookID int `json:"book_id"`
					Book   struct{ Slug string }
				} `json:"user_books"`
			}
		}
		if err := c.query(ctx, q, vars{"after": after}, &result); err != nil {
			return nil, err
		}
		if len(result.Me) != 1 || result.Me[0].ID <= 0 || (account > 0 && result.Me[0].ID != account) {
			return nil, errors.New("Hardcover shelf account mismatch")
		}
		rows := result.Me[0].Books
		for _, row := range rows {
			if row.ID <= after {
				return nil, errors.New("invalid Hardcover shelf page")
			}
			after = row.ID
			if row.BookID > 0 && row.Book.Slug != "" {
				out[row.Book.Slug] = row.BookID
			}
		}
		if len(rows) < 250 {
			return out, nil
		}
	}
}
