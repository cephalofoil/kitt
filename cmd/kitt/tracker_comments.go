package main

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// trackerComment is one comment on an issue. Mine: written by the account kitt posts as.
type trackerComment struct {
	ID      string
	Body    string
	Mine    bool
	Author  string
	Created time.Time
}

// newestLast puts comments in the order they were written.
func newestLast(list []trackerComment) []trackerComment {
	slices.SortStableFunc(list, func(a, b trackerComment) int { return a.Created.Compare(b.Created) })
	return list
}

// commentEditor is a tracker whose comments kitt keeps up to date: a proof sheet has
// one comment per issue, edited in place with each new version.
type commentEditor interface {
	postComment(issue, body string) (id string, err error)
	editComment(id, body string) error
	deleteComment(id string) error
	// comments are all of an issue's, newest last.
	comments(issue string) ([]trackerComment, error)
}

// --- Linear ----------------------------------------------------------------------

func (l *linearTracker) postComment(issue, body string) (string, error) {
	n, err := l.node(issue)
	if err != nil {
		return "", err
	}
	var out struct {
		CommentCreate struct {
			Success bool `json:"success"`
			Comment struct {
				ID string `json:"id"`
			} `json:"comment"`
		} `json:"commentCreate"`
	}
	if err := l.do(`mutation($issue: String!, $body: String!) { commentCreate(input: { issueId: $issue, body: $body }) { success comment { id } } }`,
		map[string]any{"issue": n.ID, "body": body}, &out); err != nil {
		return "", err
	}
	if !out.CommentCreate.Success || out.CommentCreate.Comment.ID == "" {
		return "", fail("Linear did not take the comment on %s", issue)
	}
	return out.CommentCreate.Comment.ID, nil
}

func (l *linearTracker) editComment(id, body string) error {
	var out struct {
		CommentUpdate struct {
			Success bool `json:"success"`
		} `json:"commentUpdate"`
	}
	if err := l.do(`mutation($id: String!, $body: String!) { commentUpdate(id: $id, input: { body: $body }) { success } }`,
		map[string]any{"id": id, "body": body}, &out); err != nil {
		return err
	}
	if !out.CommentUpdate.Success {
		return fail("Linear did not update comment %s", id)
	}
	return nil
}

func (l *linearTracker) deleteComment(id string) error {
	var out struct {
		CommentDelete struct {
			Success bool `json:"success"`
		} `json:"commentDelete"`
	}
	if err := l.do(`mutation($id: String!) { commentDelete(id: $id) { success } }`, map[string]any{"id": id}, &out); err != nil {
		return err
	}
	if !out.CommentDelete.Success {
		return fail("Linear did not delete comment %s", id)
	}
	return nil
}

func (l *linearTracker) comments(issue string) ([]trackerComment, error) {
	type name struct {
		IsMe        bool   `json:"isMe"`
		DisplayName string `json:"displayName"`
		Name        string `json:"name"`
	}
	var list []trackerComment
	var after any // the first page's cursor is null
	for {
		var out struct {
			Issue *struct {
				Comments struct {
					Nodes []struct {
						ID        string    `json:"id"`
						Body      string    `json:"body"`
						CreatedAt time.Time `json:"createdAt"`
						User      *name     `json:"user"`
						// An integration's comment has no user: a bot, or a person from another tool.
						BotActor     *name `json:"botActor"`
						ExternalUser *name `json:"externalUser"`
					} `json:"nodes"`
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
				} `json:"comments"`
			} `json:"issue"`
		}
		if err := l.do(`query($id: String!, $after: String) { issue(id: $id) { comments(first: 100, after: $after) { `+
			`nodes { id body createdAt user { isMe displayName } botActor { name } externalUser { displayName } } pageInfo { hasNextPage endCursor } } } }`,
			map[string]any{"id": issue, "after": after}, &out); err != nil {
			return nil, err
		}
		if out.Issue == nil {
			return nil, fail("Linear has no issue %s", issue)
		}
		for _, n := range out.Issue.Comments.Nodes {
			c := trackerComment{ID: n.ID, Body: n.Body, Created: n.CreatedAt, Mine: n.User != nil && n.User.IsMe}
			for _, who := range []*name{n.User, n.ExternalUser, n.BotActor} {
				if who != nil && c.Author == "" {
					c.Author = cmp.Or(who.DisplayName, who.Name)
				}
			}
			list = append(list, c)
		}
		page := out.Issue.Comments.PageInfo
		if !page.HasNextPage || page.EndCursor == "" {
			return newestLast(list), nil
		}
		after = page.EndCursor
	}
}

// --- GitHub ----------------------------------------------------------------------

func ghIssueNumber(issue string) string { return strings.TrimPrefix(strings.TrimSpace(issue), "#") }

// ghGraphQL runs one GraphQL call through gh, variables as -f pairs.
func (g ghTracker) ghGraphQL(query string, vars map[string]string, out any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for k, v := range vars {
		args = append(args, "-f", k+"="+v)
	}
	text, err := run(g.dir, "gh", args...)
	if err != nil {
		return fail("%s", firstLine(text+" "+err.Error()))
	}
	var reply struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil {
		return fail("gh: an answer kitt could not read: %v", err)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(reply.Data, out)
}

func (g ghTracker) postComment(issue, body string) (string, error) {
	text, err := run(g.dir, "gh", "issue", "view", ghIssueNumber(issue), "--json", "id")
	if err != nil {
		return "", fail("issue %s: %s", issue, firstLine(text+" "+err.Error()))
	}
	var it struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &it); err != nil || it.ID == "" {
		return "", fail("issue %s: no id from gh", issue)
	}
	var out struct {
		AddComment struct {
			CommentEdge struct {
				Node struct {
					ID string `json:"id"`
				} `json:"node"`
			} `json:"commentEdge"`
		} `json:"addComment"`
	}
	if err := g.ghGraphQL(`mutation($s: ID!, $b: String!) { addComment(input: { subjectId: $s, body: $b }) { commentEdge { node { id } } } }`,
		map[string]string{"s": it.ID, "b": body}, &out); err != nil {
		return "", err
	}
	return out.AddComment.CommentEdge.Node.ID, nil
}

func (g ghTracker) editComment(id, body string) error {
	return g.ghGraphQL(`mutation($id: ID!, $b: String!) { updateIssueComment(input: { id: $id, body: $b }) { issueComment { id } } }`,
		map[string]string{"id": id, "b": body}, nil)
}

func (g ghTracker) deleteComment(id string) error {
	return g.ghGraphQL(`mutation($id: ID!) { deleteIssueComment(input: { id: $id }) { clientMutationId } }`,
		map[string]string{"id": id}, nil)
}

func (g ghTracker) comments(issue string) ([]trackerComment, error) {
	text, err := run(g.dir, "gh", "issue", "view", ghIssueNumber(issue), "--json", "comments")
	if err != nil {
		return nil, fail("issue %s: %s", issue, firstLine(text+" "+err.Error()))
	}
	var it struct {
		Comments []struct {
			ID              string    `json:"id"`
			Body            string    `json:"body"`
			ViewerDidAuthor bool      `json:"viewerDidAuthor"`
			CreatedAt       time.Time `json:"createdAt"`
			Author          struct {
				Login string `json:"login"`
			} `json:"author"`
		} `json:"comments"`
	}
	if err := json.Unmarshal([]byte(text), &it); err != nil {
		return nil, fail("issue %s: %v", issue, err)
	}
	var list []trackerComment
	for _, c := range it.Comments {
		list = append(list, trackerComment{ID: c.ID, Body: c.Body, Mine: c.ViewerDidAuthor, Author: c.Author.Login, Created: c.CreatedAt})
	}
	return newestLast(list), nil
}
