package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Devpad reads a pull request's discussion as it follows it: the reviews,
// the comments on lines of the change, and the comments on the pull request
// as a whole. Anyone who can see the repository can write there, so all of
// it is untrusted: each comment is kept with its author's login, its body is
// cleaned and cut, links to it are built from the host's own address, and
// it reaches an agent only where the user sends it, quoted as its author's.
//
// Each comment says whether its author is one of the repository's own
// people, as only their new comments count as needing the user. GitHub
// says so of each (owner, member or collaborator); GitLab doesn't, so
// devpad asks whether the author is a member of the project with at least
// Developer access, and keeps the answer for an hour.

// CommentKind is what a comment of a pull request's discussion is.
type CommentKind string

const (
	// CommentReview is a review's verdict and summary, as GitHub has them.
	// GitLab keeps none: a review there is the comments it left.
	CommentReview CommentKind = "review"
	// CommentLine is a comment on a line, or a file, of the change.
	CommentLine CommentKind = "line"
	// CommentConversation is a comment on the pull request as a whole.
	CommentConversation CommentKind = "conversation"
)

// CommentReviewState is the verdict of a review.
type CommentReviewState string

const (
	ReviewStateNone             CommentReviewState = ""
	ReviewStateApproved         CommentReviewState = "approved"
	ReviewStateChangesRequested CommentReviewState = "changes_requested"
	ReviewStateCommented        CommentReviewState = "commented"
	// ReviewStateDismissed is an approval or a request for changes a
	// maintainer took back.
	ReviewStateDismissed CommentReviewState = "dismissed"
)

// PullRequestComment is a review or a comment of a pull request, as its
// forge has it. Its ID is the forge's, unique among comments of its kind.
type PullRequestComment struct {
	ID   string
	Kind CommentKind
	// ReviewState is a review's verdict, set for CommentReview only.
	ReviewState CommentReviewState
	// ReviewID is the review a line comment was left in, on GitHub; empty
	// where it was left in none devpad keeps.
	ReviewID string
	// ReplyTo is the first comment of the thread this one answers, of the
	// same kind; empty for a comment that starts one.
	ReplyTo string
	// Author is the login of who wrote it; empty where the forge gives
	// none devpad can read.
	Author string
	// Maintainer says the author is one of the repository's own people:
	// on GitHub its owner, a member of its organization or a collaborator,
	// on GitLab a member of the project with Developer access or more.
	Maintainer bool
	// Own says the author is the account that opened the pull request,
	// which is the user's own.
	Own bool
	// Bot says the author is an app's account, as the forge says.
	Bot bool
	// Body is the comment in Markdown, cleaned and cut to
	// maxCommentBodyRunes; BodyCut says it was.
	Body    string
	BodyCut bool
	// Path is the file a line comment is on, and Line its line there: in
	// the change's new version, or in its old one where OldSide says so.
	// Line is 0 for a comment on the whole file.
	Path    string
	Line    int
	OldSide bool
	// Outdated says the lines a line comment was left on have changed
	// since, so it is no longer on the change as it is now: GitHub no
	// longer places it, and GitLab couldn't carry it to the pull request's
	// head. Line is then where it was left.
	Outdated bool
	// Resolved says the thread it starts is resolved, where the forge says
	// so (GitLab).
	Resolved bool
	// CommitSHA is the commit it was left on, where the forge says.
	CommitSHA string
	// URL is its place on the forge, built from the host's own address.
	URL       string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Discussion is a pull request's reviews and comments, oldest first.
// Complete says devpad read all of it; otherwise it read as many pages as
// it reads, and a comment it didn't find may still be there.
type Discussion struct {
	Comments []PullRequestComment
	Complete bool
}

const (
	// maxCommentBodyRunes is how much of a comment devpad keeps.
	maxCommentBodyRunes = 20_000
	// maxCommentPathBytes bounds a line comment's path.
	maxCommentPathBytes = 4096
	// maxDiscussionPages bounds the pages of each list of a pull request's
	// reviews and comments devpad reads, a hundred to a page.
	maxDiscussionPages = 5
	// memberFresh is how long devpad keeps whether a GitLab account is a
	// member of a project, and memberRetry how long it waits to ask again
	// where GitLab wouldn't say.
	memberFresh = time.Hour
	memberRetry = 5 * time.Minute
)

// gitLabBot matches the accounts GitLab makes for project and group access
// tokens, which its API doesn't otherwise mark as bots.
var gitLabBot = regexp.MustCompile(`^(project|group)_\d+_bot`)

// cleanComment makes a comment safe to keep and show, and reports false
// where it can't be: no id devpad can read, or a kind or review state
// devpad doesn't know.
func cleanComment(c PullRequestComment, h Host, path string, number int64) (PullRequestComment, bool) {
	if !validCommentID(c.ID) || (c.ReplyTo != "" && !validCommentID(c.ReplyTo)) || (c.ReviewID != "" && !validCommentID(c.ReviewID)) {
		return PullRequestComment{}, false
	}
	switch c.Kind {
	case CommentReview:
		switch c.ReviewState {
		case ReviewStateApproved, ReviewStateChangesRequested, ReviewStateCommented, ReviewStateDismissed:
		default:
			return PullRequestComment{}, false
		}
		c.ReplyTo, c.ReviewID = "", ""
	case CommentLine, CommentConversation:
		c.ReviewState = ReviewStateNone
	default:
		return PullRequestComment{}, false
	}
	if c.Kind != CommentLine {
		c.Path, c.Line, c.OldSide, c.Outdated = "", 0, false, false
	} else if c.Path = cleanPath(c.Path); c.Path == "" {
		// A line comment on no file devpad can name is still the
		// reviewer's word, so it is kept, on no line. Its kind stays, as
		// a forge numbers each kind of comment apart.
		c.Line, c.OldSide, c.Outdated = 0, false, false
	}
	if c.Line < 0 {
		c.Line = 0
	}
	if !validLogin(c.Author) {
		c.Author, c.Maintainer, c.Own = "", false, false
	}
	c.Body, c.BodyCut = cleanBody(strings.TrimSpace(c.Body), maxCommentBodyRunes)
	c.CommitSHA = cleanSHA(c.CommitSHA)
	c.URL = commentURL(h, path, number, c)
	return c, true
}

// validCommentID reports whether s is a forge's id of a comment: digits,
// as GitHub and GitLab both give them.
func validCommentID(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// cleanPath is a line comment's file path where devpad can show it: one
// line of text, not too long, without control or format characters; empty
// otherwise.
func cleanPath(p string) string {
	if p == "" || len(p) > maxCommentPathBytes || !utf8.ValidString(p) {
		return ""
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ""
		}
	}
	return p
}

// commentURL is a comment's place on its forge, built from the host's own
// address: the pull request's page, at the comment.
func commentURL(h Host, path string, number int64, c PullRequestComment) string {
	base := pullRequestURL(h, path, number)
	if h.Kind == KindGitLab {
		return base + "#note_" + c.ID
	}
	switch c.Kind {
	case CommentReview:
		return base + "#pullrequestreview-" + c.ID
	case CommentLine:
		return base + "#discussion_r" + c.ID
	default:
		return base + "#issuecomment-" + c.ID
	}
}

// discussionOf cleans what an adapter read of a pull request's discussion,
// leaving out what it can't keep, oldest first.
func discussionOf(h Host, path string, number int64, comments []PullRequestComment, complete bool) *Discussion {
	d := &Discussion{Complete: complete, Comments: make([]PullRequestComment, 0, len(comments))}
	// A comment can be on two pages, where others were written between
	// reading them.
	seen := make(map[string]bool, len(comments))
	for _, c := range comments {
		if c, ok := cleanComment(c, h, path, number); ok && !seen[string(c.Kind)+" "+c.ID] {
			seen[string(c.Kind)+" "+c.ID] = true
			d.Comments = append(d.Comments, c)
		}
	}
	sort.SliceStable(d.Comments, func(i, j int) bool { return d.Comments[i].CreatedAt.Before(d.Comments[j].CreatedAt) })
	return d
}

type gitHubCommentUser struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// author is who wrote a comment: their login, and whether they are an
// app's account.
func (u *gitHubCommentUser) author() (string, bool) {
	if u == nil {
		return "", false
	}
	return u.Login, u.Type == "Bot" || strings.HasSuffix(u.Login, "[bot]")
}

type gitHubReviewComment struct {
	ID                  int64              `json:"id"`
	PullRequestReviewID *int64             `json:"pull_request_review_id"`
	InReplyToID         *int64             `json:"in_reply_to_id"`
	User                *gitHubCommentUser `json:"user"`
	Body                string             `json:"body"`
	AuthorAssociation   string             `json:"author_association"`
	Path                string             `json:"path"`
	Line                *int               `json:"line"`
	OriginalLine        *int               `json:"original_line"`
	Side                string             `json:"side"`
	SubjectType         string             `json:"subject_type"`
	CommitID            string             `json:"commit_id"`
	OriginalCommitID    string             `json:"original_commit_id"`
	CreatedAt           time.Time          `json:"created_at"`
	UpdatedAt           time.Time          `json:"updated_at"`
}

type gitHubIssueComment struct {
	ID                int64              `json:"id"`
	User              *gitHubCommentUser `json:"user"`
	Body              string             `json:"body"`
	AuthorAssociation string             `json:"author_association"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

// gitHubReviewStates are GitHub's states of a submitted review; a pending
// one is its author's draft, which nobody else sees.
var gitHubReviewStates = map[string]CommentReviewState{
	"APPROVED":          ReviewStateApproved,
	"CHANGES_REQUESTED": ReviewStateChangesRequested,
	"COMMENTED":         ReviewStateCommented,
	"DISMISSED":         ReviewStateDismissed,
}

// discussion reads a pull request's discussion on GitHub, given its reviews
// as read for its review decision: each review with a verdict or a summary,
// the comments on its lines, and those on the pull request as a whole.
func (g *gitHub) discussion(ctx context.Context, token, path, api string, number int64, author string, reviews []gitHubReview, reviewsComplete bool, cond *Conditional) (*Discussion, error) {
	own := func(login string) bool { return login != "" && strings.EqualFold(login, author) }
	var comments []PullRequestComment
	kept := map[string]bool{}
	for _, rv := range reviews {
		state, ok := gitHubReviewStates[rv.State]
		if !ok || rv.ID <= 0 {
			continue
		}
		// A review that only comments, and says nothing itself, is how
		// GitHub keeps line comments and replies: they show on their own.
		if state == ReviewStateCommented && strings.TrimSpace(rv.Body) == "" {
			continue
		}
		login, bot := rv.User.author()
		id := strconv.FormatInt(rv.ID, 10)
		kept[id] = true
		at := rv.SubmittedAt
		comments = append(comments, PullRequestComment{
			ID: id, Kind: CommentReview, ReviewState: state,
			Author: login, Bot: bot, Own: own(login), Maintainer: maintainer(rv.AuthorAssociation) && !bot,
			Body: rv.Body, CommitSHA: rv.CommitID, CreatedAt: at, UpdatedAt: at,
		})
	}

	lineComments, linesComplete, err := readPages[gitHubReviewComment](ctx, g.c, token, fmt.Sprintf("%s/pulls/%d/comments", api, number), cond)
	if err != nil {
		return nil, err
	}
	for _, rc := range lineComments {
		login, bot := rc.User.author()
		c := PullRequestComment{
			ID: strconv.FormatInt(rc.ID, 10), Kind: CommentLine,
			Author: login, Bot: bot, Own: own(login), Maintainer: maintainer(rc.AuthorAssociation) && !bot,
			Body: rc.Body, Path: rc.Path, OldSide: rc.Side == "LEFT",
			CommitSHA: rc.OriginalCommitID, CreatedAt: rc.CreatedAt, UpdatedAt: rc.UpdatedAt,
		}
		if rc.PullRequestReviewID != nil && kept[strconv.FormatInt(*rc.PullRequestReviewID, 10)] {
			c.ReviewID = strconv.FormatInt(*rc.PullRequestReviewID, 10)
		}
		if rc.InReplyToID != nil && *rc.InReplyToID > 0 {
			c.ReplyTo = strconv.FormatInt(*rc.InReplyToID, 10)
		}
		switch {
		case rc.SubjectType == "file":
		case rc.Line != nil:
			c.Line = *rc.Line
		case rc.OriginalLine != nil:
			// The line is no longer in the change as it is now.
			c.Line, c.Outdated = *rc.OriginalLine, true
		}
		comments = append(comments, c)
	}

	issueComments, issuesComplete, err := readPages[gitHubIssueComment](ctx, g.c, token, fmt.Sprintf("%s/issues/%d/comments", api, number), cond)
	if err != nil {
		return nil, err
	}
	for _, ic := range issueComments {
		login, bot := ic.User.author()
		comments = append(comments, PullRequestComment{
			ID: strconv.FormatInt(ic.ID, 10), Kind: CommentConversation,
			Author: login, Bot: bot, Own: own(login), Maintainer: maintainer(ic.AuthorAssociation) && !bot,
			Body: ic.Body, CreatedAt: ic.CreatedAt, UpdatedAt: ic.UpdatedAt,
		})
	}
	return discussionOf(g.c.host, path, number, comments, reviewsComplete && linesComplete && issuesComplete), nil
}

type gitLabNoteAuthor struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type gitLabNote struct {
	ID        int64             `json:"id"`
	Type      *string           `json:"type"`
	Body      string            `json:"body"`
	Author    *gitLabNoteAuthor `json:"author"`
	System    bool              `json:"system"`
	Resolved  bool              `json:"resolved"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	Position  *struct {
		HeadSHA string  `json:"head_sha"`
		NewPath *string `json:"new_path"`
		OldPath *string `json:"old_path"`
		NewLine *int    `json:"new_line"`
		OldLine *int    `json:"old_line"`
	} `json:"position"`
}

type gitLabDiscussion struct {
	ID    string       `json:"id"`
	Notes []gitLabNote `json:"notes"`
}

// discussion reads a merge request's discussions on GitLab: each thread's
// notes, those on lines of the change and those on the merge request as a
// whole, leaving out the notes GitLab writes itself, such as "approved
// this merge request". head is the merge request's head: GitLab carries a
// line comment's position to each new head where it still finds its
// lines, so one it left on another commit is outdated.
func (g *gitLab) discussion(ctx context.Context, token, path, mrPath, head string, number int64, author string, cond *Conditional) (*Discussion, error) {
	var comments []PullRequestComment
	discussions, complete, err := readPages[gitLabDiscussion](ctx, g.c, token, mrPath+"/discussions", cond)
	if err != nil {
		return nil, err
	}
	for _, d := range discussions {
		root := ""
		for _, n := range d.Notes {
			if n.System || n.ID <= 0 {
				continue
			}
			c := PullRequestComment{
				ID: strconv.FormatInt(n.ID, 10), Kind: CommentConversation, ReplyTo: root,
				Body: n.Body, Resolved: n.Resolved, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt,
			}
			if n.Author != nil {
				c.Author = n.Author.Username
				c.Bot = gitLabBot.MatchString(c.Author)
				c.Own = c.Author != "" && strings.EqualFold(c.Author, author)
				if !c.Bot && !c.Own && validLogin(c.Author) {
					member, err := g.member(ctx, token, path, n.Author.ID, cond)
					if err != nil {
						return nil, err
					}
					c.Maintainer = member
				}
			}
			if p := n.Position; n.Type != nil && *n.Type == "DiffNote" && p != nil {
				c.Kind, c.CommitSHA = CommentLine, p.HeadSHA
				switch {
				case p.NewLine != nil && p.NewPath != nil:
					c.Path, c.Line = *p.NewPath, *p.NewLine
				case p.OldLine != nil && p.OldPath != nil:
					c.Path, c.Line, c.OldSide = *p.OldPath, *p.OldLine, true
				case p.NewPath != nil:
					c.Path = *p.NewPath
				}
				c.Outdated = head != "" && cleanSHA(p.HeadSHA) != head
			}
			if root == "" {
				root = c.ID
			}
			comments = append(comments, c)
		}
	}
	// A thread's replies are of its first note's kind.
	kinds := map[string]CommentKind{}
	for i := range comments {
		c := &comments[i]
		if c.ReplyTo == "" {
			kinds[c.ID] = c.Kind
			continue
		}
		if k, ok := kinds[c.ReplyTo]; ok {
			c.Kind = k
		}
		if c.Kind != CommentLine {
			c.Path, c.Line, c.OldSide, c.Outdated = "", 0, false, false
		}
	}
	return discussionOf(g.c.host, path, number, comments, complete), nil
}

// member reports whether a GitLab account is a member of the project at
// path with Developer access or more, counting its groups and groups the
// project is shared with. What the forge says is kept for memberFresh in
// cond. Where it won't say, as when it refuses the token the project's
// members for now, the account counts as none, and devpad asks again after
// memberRetry: the merge request service keeps a comment's author a
// maintainer once it has read them as one, and takes a recent comment it
// learns is a maintainer's as news.
func (g *gitLab) member(ctx context.Context, token, path string, userID int64, cond *Conditional) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	key := "member " + strings.ToLower(path) + " " + strconv.FormatInt(userID, 10)
	if v, ok := cond.remembered(key, g.c.now()); ok {
		return v, nil
	}
	var m struct {
		AccessLevel int `json:"access_level"`
	}
	_, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path)+"/members/all/"+strconv.FormatInt(userID, 10), &m)
	var member bool
	switch {
	case err == nil:
		member = m.AccessLevel >= gitLabDeveloper
	case errors.Is(err, errNotFound):
		// Not a member, as GitLab says.
	case secondary(err):
		cond.remember(key, false, g.c.now().Add(memberRetry))
		return false, nil
	default:
		return false, err
	}
	cond.remember(key, member, g.c.now().Add(memberFresh))
	return member, nil
}

// listPerPage is how many items devpad asks for on each page of a list.
const listPerPage = 100

// listPage is one page of a list as a Conditional keeps it: its items, and
// the number of the list's last page as devpad last learned it, 0 where it
// doesn't know.
type listPage[T any] struct {
	items []T
	last  int
}

// pageRead is one page of a list as devpad read it: its items, and the
// number of the list's last page that came with them, 0 where none did.
// Fresh says the forge sent them now; otherwise it said they are as devpad
// kept them, and the last page kept with them is as devpad last learned
// it, which the list may have grown or shrunk past since: new items go on
// its last pages and leave the first as it was.
type pageRead[T any] struct {
	items []T
	last  int
	fresh bool
}

// getPage reads one page of a list as getConditional does, with the number
// of the list's last page. Plain asks without the kept tag, for an answer
// with the forge's Link header as it is now, and keeps that answer.
func getPage[T any](ctx context.Context, c *apiClient, token, path string, cond *Conditional, plain bool) (pageRead[T], error) {
	var out []T
	if cond == nil {
		h, err := c.get(ctx, token, path, &out)
		if err != nil {
			return pageRead[T]{}, err
		}
		return pageRead[T]{items: out, last: lastPage(h), fresh: true}, nil
	}
	etag := ""
	kept, ok := cond.lookup(path)
	if ok && !plain {
		etag = kept.etag
	}
	h, err := c.getIfChanged(ctx, token, path, etag, &out)
	if errors.Is(err, errNotModified) {
		if v, ok := kept.value.(listPage[T]); ok {
			return pageRead[T]{items: v.items, last: v.last}, nil
		}
		cond.keep(path, "", nil)
		h, err = c.get(ctx, token, path, &out)
	}
	if err != nil {
		return pageRead[T]{}, err
	}
	last := lastPage(h)
	cond.keep(path, cleanETag(h.Get("ETag")), listPage[T]{items: out, last: last})
	return pageRead[T]{items: out, last: last, fresh: true}, nil
}

// readPages reads a list of a pull request's reviews or comments, oldest
// first, a hundred to a page: all of it where it has at most
// maxDiscussionPages pages, else its first page and its last ones, so that
// the newest are never the ones left out. It reports whether it read all of
// it.
//
// The number of the list's last page comes with each page the forge sends,
// so a first page it says is unchanged names the last page as it was when
// devpad last read it: findLastPage looks from there for where the list
// ends now, and the first page's kept answer then remembers it.
func readPages[T any](ctx context.Context, c *apiClient, token, list string, cond *Conditional) ([]T, bool, error) {
	path := func(n int) string { return fmt.Sprintf("%s?per_page=%d&page=%d", list, listPerPage, n) }
	// Each page is read once a call, as finding the last page reads some
	// of those it then reads for their items.
	pages := map[int]pageRead[T]{}
	get := func(n int, plain bool) (pageRead[T], error) {
		if p, ok := pages[n]; ok && !plain {
			return p, nil
		}
		p, err := getPage[T](ctx, c, token, path(n), cond, plain)
		if err != nil {
			return pageRead[T]{}, err
		}
		pages[n] = p
		return p, nil
	}
	first, err := get(1, false)
	if err != nil {
		return nil, false, err
	}
	last := first.last
	if len(first.items) == listPerPage && (!first.fresh || last < 2) {
		if last, err = findLastPage(get, first); err != nil {
			return nil, false, err
		}
		if first = pages[1]; !first.fresh && last != first.last {
			cond.update(path(1), listPage[T]{items: first.items, last: last})
		}
	}
	if len(first.items) < listPerPage {
		return first.items, true, nil
	}

	from, to := 2, maxDiscussionPages
	switch {
	case last > maxDiscussionPages:
		from, to = last-maxDiscussionPages+2, last
	case last > 0:
		to = last
	}
	all := slices.Clone(first.items)
	for n := from; n <= to; n++ {
		p, err := get(n, false)
		if err != nil {
			return nil, false, err
		}
		all = append(all, p.items...)
		if len(p.items) < listPerPage {
			// It read through to the end, and all of it where it left out
			// no pages between.
			return all, from == 2, nil
		}
	}
	// It read through to the last page, where it knows which that is.
	return all, from == 2 && last > 0, nil
}

// findLastPage finds the number of a list's last page now, given its first
// page, which is full: 1 where the list ends there, 0 where the forge names
// no last page and devpad didn't find it. It reads on from the last page
// the first page names, or from the second, while the pages it reads are
// full and don't name a last page as the forge has it now; where that
// doesn't find the end within as many pages as it reads after the first,
// or finds the list ends before where it started, it asks for the first
// page again plainly (getPage), which comes with the last page as it is
// now. get reads a page by its number, plainly or not.
func findLastPage[T any](get func(n int, plain bool) (pageRead[T], error), first pageRead[T]) (int, error) {
	start := max(first.last, 2)
	for n := start; n < start+maxDiscussionPages-1; n++ {
		p, err := get(n, false)
		if err != nil {
			return 0, err
		}
		switch {
		case len(p.items) == 0 && (n == 2 || n > start):
			// The page before is full, and the last.
			return n - 1, nil
		case len(p.items) == 0:
			// The list shrank since devpad last learned where it ends.
			return askAgain(get, first)
		case len(p.items) < listPerPage:
			return n, nil
		case p.fresh && p.last >= n:
			return p.last, nil
		}
	}
	return askAgain(get, first)
}

// askAgain is the number of a list's last page as its first page, asked
// for plainly, says it is now; 0 where it names none. A first page the
// forge sent fresh already did.
func askAgain[T any](get func(n int, plain bool) (pageRead[T], error), first pageRead[T]) (int, error) {
	if first.fresh {
		return first.last, nil
	}
	p, err := get(1, true)
	if err != nil {
		return 0, err
	}
	return p.last, nil
}

// lastPage reads from an answer's Link header the number of a list's last
// page, as GitHub and GitLab both give it with rel="last"; 0 where it
// gives none.
func lastPage(h http.Header) int {
	for _, link := range strings.Split(h.Get("Link"), ",") {
		target, params, ok := strings.Cut(link, ";")
		if !ok {
			continue
		}
		isLast := false
		for _, p := range strings.Split(params, ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(k, "rel") && strings.Trim(v, `"`) == "last" {
				isLast = true
			}
		}
		if !isLast {
			continue
		}
		u, err := url.Parse(strings.Trim(strings.TrimSpace(target), "<>"))
		if err != nil {
			return 0
		}
		if n, err := strconv.Atoi(u.Query().Get("page")); err == nil && n > 0 {
			return n
		}
		return 0
	}
	return 0
}

// memo is an answer devpad keeps until a time, without asking again.
type memo struct {
	value bool
	until time.Time
}

// maxMemos bounds the answers a Conditional keeps until a time.
const maxMemos = 500

// remembered returns the answer kept for key, if it is still fresh at now.
// A nil Conditional keeps nothing.
func (c *Conditional) remembered(key string, now time.Time) (bool, bool) {
	if c == nil {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.memos[key]
	if !ok || !now.Before(m.until) {
		return false, false
	}
	return m.value, true
}

// remember keeps an answer for key until a time.
func (c *Conditional) remember(key string, value bool, until time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.memos == nil || len(c.memos) >= maxMemos {
		c.memos = make(map[string]memo)
	}
	c.memos[key] = memo{value: value, until: until}
}
