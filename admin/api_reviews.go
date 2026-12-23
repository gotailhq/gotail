package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/internal/refusal"
)

type reviewView struct {
	Status      string `json:"status"` // waiting, approved, rejected or withdrawn
	SubmittedBy string `json:"submitted_by"`
	SubmittedAt string `json:"submitted_at"`
	Note        string `json:"note,omitempty"`
	DecidedBy   string `json:"decided_by,omitempty"`
	DecidedAt   string `json:"decided_at,omitempty"`
	Comment     string `json:"comment,omitempty"`
	Own         bool   `json:"own"` // submitted by the signed-in account
}

func (s *Server) reviewViews(ctx context.Context, reviews []page.Review) ([]reviewView, error) {
	var ids []uint
	for _, r := range reviews {
		ids = append(ids, r.SubmittedBy, r.DecidedBy)
	}
	names, err := s.accountNames(ctx, ids)
	views := make([]reviewView, len(reviews))
	for i, r := range reviews {
		views[i] = reviewView{
			r.Status, names[r.SubmittedBy], fmtTime(&r.SubmittedAt), r.Note,
			names[r.DecidedBy], fmtTime(r.DecidedAt), r.Comment, r.SubmittedBy == accountID(ctx),
		}
	}
	return views, err
}

func (s *Server) openReview(ctx context.Context, pageID uint) (*reviewView, error) {
	open, err := s.pages.OpenReviews(ctx, []uint{pageID})
	review, ok := open[pageID]
	if err != nil || !ok {
		return nil, err
	}
	views, err := s.reviewViews(ctx, []page.Review{review})
	return &views[0], err
}

func (s *Server) addReviews(ctx context.Context, rows []pageRow) error {
	ids := make([]uint, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	open, err := s.pages.OpenReviews(ctx, ids)
	for i, row := range rows {
		rows[i].Review = open[row.ID].Status
	}
	return err
}

// versionOf tells one content from another, so that a request can say which one it is about.
func versionOf(fields []FieldView) string {
	content, _ := json.Marshal(contentSnapshot(fields))
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

func (s *Server) apiPageSubmit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.reviewAction(w, r, func(ctx context.Context, obj page.PageInterface) error {
		if err := checkPublishable(obj); err != nil {
			return err
		}
		return s.pages.Submit(ctx, obj, accountID(ctx), in.Note)
	})
}

func (s *Server) apiPageWithdraw(w http.ResponseWriter, r *http.Request) {
	s.reviewAction(w, r, func(ctx context.Context, obj page.PageInterface) error {
		return s.pages.Withdraw(ctx, obj, accountID(ctx))
	})
}

func (s *Server) apiPageSendBack(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Comment string `json:"comment"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.reviewAction(w, r, func(ctx context.Context, obj page.PageInterface) error {
		return s.pages.SendBack(ctx, obj, accountID(ctx), in.Comment)
	})
}

// apiPageApprove publishes a waiting page. version names the content that the reviewer
// has seen: another one is refused.
func (s *Server) apiPageApprove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.reviewAction(w, r, func(ctx context.Context, obj page.PageInterface) error {
		if in.Version != versionOf(pageFormFields(obj)) {
			return refusal.Taken("", "The page has changed since you opened it. Please look at it again.")
		}
		if err := checkPublishable(obj); err != nil {
			return err
		}
		if err := s.pages.Approve(ctx, obj, accountID(ctx)); err != nil {
			return err
		}
		s.markLatestRevisionPublished(ctx, obj)
		return nil
	})
}

func (s *Server) reviewAction(w http.ResponseWriter, r *http.Request, act func(context.Context, page.PageInterface) error) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := act(r.Context(), obj); err != nil {
		s.saveError(w, r, err)
		return
	}
	review, err := s.openReview(r.Context(), obj.GetBasePage().ID)
	if err != nil {
		s.fail(w, r, "reading the review", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"review": review})
}

func (s *Server) apiPageReviews(w http.ResponseWriter, r *http.Request) {
	base, _, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	reviews, err := s.pages.PageReviews(r.Context(), base.ID)
	if err != nil {
		s.fail(w, r, "reading the reviews", err)
		return
	}
	views, err := s.reviewViews(r.Context(), reviews)
	if err != nil {
		s.fail(w, r, "reading the reviewers", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"reviews": views})
}

type reviewedPage struct {
	pageRow
	Request reviewView `json:"request"`
}

// apiReviews lists the pages that need the signed-in account.
func (s *Server) apiReviews(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	waiting, sentBack, err := s.pages.ReviewsFor(ctx, accountID(ctx))
	if err != nil {
		s.fail(w, r, "listing the reviews", err)
		return
	}
	if !s.can(r, rbac.PermPageApprove) && !s.can(r, rbac.PermPageReject) {
		waiting = nil
	}
	out := H{}
	for name, reviews := range map[string][]page.Review{"waiting": waiting, "sent_back": sentBack} {
		if out[name], err = s.reviewedPages(ctx, reviews); err != nil {
			s.fail(w, r, "listing the reviews", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) reviewedPages(ctx context.Context, reviews []page.Review) ([]reviewedPage, error) {
	ids := make([]uint, len(reviews))
	for i, review := range reviews {
		ids[i] = review.PageID
	}
	pages, err := s.pages.GetPages(ctx, ids)
	if err != nil {
		return nil, err
	}
	views, err := s.reviewViews(ctx, reviews)
	if err != nil {
		return nil, err
	}
	found, rows := []page.BasePage{}, []pageRow{}
	out := []reviewedPage{}
	for i, id := range ids {
		if p, ok := pages[id]; ok {
			found, rows = append(found, p), append(rows, rowOf(&p))
			out = append(out, reviewedPage{Request: views[i]})
		}
	}
	if err := s.addLocations(ctx, found, rows); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].pageRow = rows[i]
	}
	return out, nil
}

// mayTouchLive refuses to delete or move what visitors see to an account that could not
// take it offline or publish it.
func (s *Server) mayTouchLive(r *http.Request, action string, p *page.BasePage) error {
	needed, does := rbac.PermPageUnpublish, "take it offline"
	switch action {
	case "delete":
	case "move":
		needed, does = rbac.PermPagePublish, "change its address"
	default:
		return nil
	}
	if s.can(r, needed) {
		return nil
	}
	live, err := s.pages.HasLivePages(r.Context(), p)
	if err != nil {
		return err
	}
	if live {
		return refusal.New("“%s” or a page below it is published, and your group may not %s.", p.Title, does)
	}
	return nil
}
