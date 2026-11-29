package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// linearEndpoint and linearTransport are swapped in tests.
var (
	linearEndpoint                    = "https://api.linear.app/graphql"
	linearTransport http.RoundTripper = http.DefaultTransport
)

type linearTracker struct{ key, team string }

func newLinear(key, team string) *linearTracker { return &linearTracker{key: key, team: team} }

func (*linearTracker) kind() string { return "linear" }

const linearFields = `id identifier title description branchName url createdAt updatedAt state { name } labels { nodes { name } }`

type linearNode struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	BranchName  string    `json:"branchName"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	State       struct {
		Name string `json:"name"`
	} `json:"state"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
}

func (n linearNode) issue() Issue {
	issue := Issue{Ticket: n.Identifier, Title: n.Title, Body: n.Description, URL: n.URL, Branch: n.BranchName,
		State: n.State.Name, Created: n.CreatedAt, Updated: n.UpdatedAt}
	for _, l := range n.Labels.Nodes {
		issue.Labels = append(issue.Labels, l.Name)
	}
	return issue
}

// do sends one GraphQL request. Linear takes the key as the whole Authorization
// header. Whatever comes back is scrubbed of the key before it becomes an error.
func (l *linearTracker) do(query string, vars map[string]any, out any) error {
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequest(http.MethodPost, linearEndpoint, bytes.NewReader(body))
	if err != nil {
		return fail("%s", scrubKey(err.Error(), l.key))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", l.key)
	resp, err := (&http.Client{Timeout: 30 * time.Second, Transport: linearTransport}).Do(req)
	if err != nil {
		return fail("Linear: %s", scrubKey(err.Error(), l.key))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	var reply struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(raw, &reply)
	if len(reply.Errors) > 0 {
		return fail("Linear: %s", scrubKey(reply.Errors[0].Message, l.key))
	}
	if resp.StatusCode != http.StatusOK {
		return fail("Linear answered %d: %s", resp.StatusCode, scrubKey(firstLine(string(raw)), l.key))
	}
	if err := json.Unmarshal(reply.Data, out); err != nil {
		return fail("Linear: an answer kitt could not read: %v", err)
	}
	return nil
}

func (l *linearTracker) node(id string) (linearNode, error) {
	var out struct {
		Issue *linearNode `json:"issue"`
	}
	if err := l.do(`query($id: String!) { issue(id: $id) { `+linearFields+` } }`, map[string]any{"id": id}, &out); err != nil {
		return linearNode{}, err
	}
	if out.Issue == nil {
		return linearNode{}, fail("Linear has no issue %s", id)
	}
	return *out.Issue, nil
}

func (l *linearTracker) issue(id string) (Issue, error) {
	n, err := l.node(id)
	return n.issue(), err
}

func (l *linearTracker) list(state string) ([]Issue, error) {
	const query = `query($team: String!, $state: String!, $after: String) {
  issues(first: 100, after: $after, filter: { team: { key: { eq: $team } }, state: { name: { eq: $state } } }) {
    nodes { ` + linearFields + ` }
    pageInfo { hasNextPage endCursor }
  } }`
	var issues []Issue
	var after any
	for page := 0; page < 20; page++ {
		var out struct {
			Issues struct {
				Nodes    []linearNode `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := l.do(query, map[string]any{"team": l.team, "state": state, "after": after}, &out); err != nil {
			return nil, err
		}
		for _, n := range out.Issues.Nodes {
			issues = append(issues, n.issue())
		}
		if !out.Issues.PageInfo.HasNextPage {
			break
		}
		after = out.Issues.PageInfo.EndCursor
	}
	return issues, nil
}

func (l *linearTracker) setState(id, state string) error {
	var states struct {
		WorkflowStates struct {
			Nodes []struct {
				ID string `json:"id"`
			} `json:"nodes"`
		} `json:"workflowStates"`
	}
	if err := l.do(`query($team: String!, $name: String!) { workflowStates(filter: { team: { key: { eq: $team } }, name: { eq: $name } }) { nodes { id } } }`,
		map[string]any{"team": l.team, "name": state}, &states); err != nil {
		return err
	}
	if len(states.WorkflowStates.Nodes) == 0 {
		return fail("team %s has no state %q", l.team, state)
	}
	var out struct {
		IssueUpdate struct {
			Success bool `json:"success"`
		} `json:"issueUpdate"`
	}
	if err := l.do(`mutation($id: String!, $state: String!) { issueUpdate(id: $id, input: { stateId: $state }) { success } }`,
		map[string]any{"id": id, "state": states.WorkflowStates.Nodes[0].ID}, &out); err != nil {
		return err
	}
	if !out.IssueUpdate.Success {
		return fail("Linear did not move %s to %q", id, state)
	}
	return nil
}

func (l *linearTracker) comment(id, body string) error {
	n, err := l.node(id)
	if err != nil {
		return err
	}
	var out struct {
		CommentCreate struct {
			Success bool `json:"success"`
		} `json:"commentCreate"`
	}
	if err := l.do(`mutation($issue: String!, $body: String!) { commentCreate(input: { issueId: $issue, body: $body }) { success } }`,
		map[string]any{"issue": n.ID, "body": body}, &out); err != nil {
		return err
	}
	if !out.CommentCreate.Success {
		return fail("Linear did not take the comment on %s", id)
	}
	return nil
}
