package hardcover

import (
	"context"
	"errors"
	"strings"
	"time"

	"kavita/internal/catalog"
)

func quoteText(s string) string {
	// Quotes from the original app may already have a comment appended.
	text, _, _ := strings.Cut(s, "\n\nNote:")
	return strings.Join(strings.Fields(text), " ")
}

// Recheck the journal for this book before inserting. This handles an
// interrupted write even when the server committed before the reply was lost.
func (c *client) quotes(ctx context.Context, book int, notes []catalog.Note, mark func(string, int) error) error {
	var identity struct{ Me []struct{ ID int } }
	if err := c.query(ctx, `query{me{id}}`, vars{}, &identity); err != nil {
		return err
	}
	if len(identity.Me) != 1 || identity.Me[0].ID <= 0 {
		return errors.New("Hardcover account unavailable")
	}
	existing := map[string]bool{}
	after := 0
	for {
		var response struct {
			Quotes []struct {
				ID    int
				Entry string
			} `json:"reading_journals"`
		}
		err := c.query(ctx, `query($user:Int!,$book:Int!,$after:bigint!){
			reading_journals(where:{user_id:{_eq:$user},book_id:{_eq:$book},event:{_eq:"quote"},id:{_gt:$after}},order_by:{id:asc},limit:250){id entry}
		}`, vars{"user": identity.Me[0].ID, "book": book, "after": after}, &response)
		if err != nil {
			return err
		}
		if response.Quotes == nil {
			return errors.New("Hardcover journal unavailable")
		}
		if len(response.Quotes) == 0 {
			break
		}
		for _, q := range response.Quotes {
			if q.ID <= after {
				return errors.New("Hardcover journal did not advance")
			}
			after = q.ID
			existing[quoteText(q.Entry)] = true
		}
	}
	for _, n := range notes {
		text := quoteText(n.Text)
		if !existing[text] {
			quote := vars{"book_id": book, "event": "quote", "entry": strings.TrimSpace(n.Text),
				"action_at": time.Unix(n.Updated, 0).UTC().Format(time.DateOnly), "privacy_setting_id": 3,
				"tags": []string{}, "metadata": vars{}, "custom": vars{"source": "Quilt"}}
			if err := c.write(ctx, `mutation($quote:ReadingJournalCreateType!){saved:insert_reading_journal(object:$quote){id errors}}`, vars{"quote": quote}); err != nil {
				return err
			}
			existing[text] = true
		}
		if err := mark(quoteKey(n), 1); err != nil {
			return err
		}
	}
	return nil
}
