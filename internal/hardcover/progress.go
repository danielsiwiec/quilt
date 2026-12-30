package hardcover

import (
	"context"
	"errors"
	"math"
)

const (
	want    = 1
	reading = 2
	read    = 3
)

type edition struct{ Pages int }
type entry struct {
	ID            int
	Status        int  `json:"status_id"`
	EditionID     *int `json:"edition_id"`
	Edition, Book edition
	Reads         []struct {
		ID        int
		Progress  float64
		Started   *string `json:"started_at"`
		EditionID *int    `json:"edition_id"`
		Edition   edition
	} `json:"user_book_reads"`
}

const shelfQuery = `query($book:Int!){
  me { id user_books(where:{book_id:{_eq:$book}}){
    id status_id edition_id edition{pages} book{pages}
    user_book_reads(where:{finished_at:{_is_null:true}},order_by:{id:desc},limit:1){
      id progress started_at edition_id edition{pages}
    }
  }}
}`

func (c *client) shelf(ctx context.Context, book int) (entry, error) {
	var response struct {
		Me []struct {
			ID      int
			Entries []entry `json:"user_books"`
		}
	}
	if err := c.query(ctx, shelfQuery, vars{"book": book}, &response); err != nil {
		return entry{}, err
	}
	if len(response.Me) != 1 || response.Me[0].ID <= 0 || response.Me[0].Entries == nil {
		return entry{}, errors.New("Hardcover shelf unavailable")
	}
	entries := response.Me[0].Entries
	if len(entries) == 0 {
		return entry{}, nil
	}
	if len(entries) > 1 || entries[0].ID <= 0 {
		return entry{ID: -1}, nil
	}
	return entries[0], nil
}

// Advance a single unambiguous entry. Leave completed, paused, abandoned and
// duplicated shelf entries alone. A status change may itself create a read.
func (c *client) progress(ctx context.Context, book, percent int) error {
	e, err := c.shelf(ctx, book)
	if err != nil {
		return err
	}
	if e.ID != 0 && e.Status != want && e.Status != reading {
		return nil
	}
	status := reading
	if percent == 1000 {
		status = read
	}
	if e.Status != status {
		if e.ID == 0 {
			err = c.write(ctx, `mutation($book:Int!,$status:Int!){saved:insert_user_book(object:{book_id:$book,status_id:$status}){id error}}`, vars{"book": book, "status": status})
		} else {
			err = c.write(ctx, `mutation($id:Int!,$status:Int!){saved:update_user_book(id:$id,object:{status_id:$status}){id error}}`, vars{"id": e.ID, "status": status})
		}
		if err != nil || status == read {
			return err
		}
		e, err = c.shelf(ctx, book)
		if err != nil {
			return err
		}
		if e.Status != reading {
			return errors.New("Hardcover did not confirm reading status")
		}
	}
	if e.Reads == nil {
		return errors.New("Hardcover did not show current reads")
	}
	id, editionID, pages := e.ID, e.EditionID, e.Edition.Pages
	var started *string
	mutation := `mutation($id:Int!,$read:DatesReadInput!){saved:insert_user_book_read(user_book_id:$id,user_book_read:$read){id error}}`
	percentage := float64(percent) / 10
	if len(e.Reads) > 0 {
		active := e.Reads[0]
		if active.ID <= 0 || active.Progress >= percentage {
			return nil
		}
		id, started = active.ID, active.Started
		if active.EditionID != nil {
			editionID, pages = active.EditionID, active.Edition.Pages
		}
		mutation = `mutation($id:Int!,$read:DatesReadInput!){saved:update_user_book_read(id:$id,object:$read){id error}}`
	}
	if pages == 0 {
		pages = e.Book.Pages
	}
	values := vars{"started_at": started, "finished_at": nil, "edition_id": editionID, "progress": percentage, "progress_pages": nil}
	if pages > 0 {
		values["progress_pages"] = min(pages-1, int(math.Round(float64(pages)*percentage/100)))
	}
	return c.write(ctx, mutation, vars{"id": id, "read": values})
}
