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
		return fail("%s", scrubSecrets(err.Error(), l.key))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", l.key)
	resp, err := (&http.Client{Timeout: 30 * time.Second, Transport: linearTransport}).Do(req)
	if err != nil {
		return fail("Linear: %s", scrubSecrets(err.Error(), l.key))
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
		return fail("Linear: %s", scrubSecrets(reply.Errors[0].Message, l.key))
	}
	if resp.StatusCode != http.StatusOK {
		return fail("Linear answered %d: %s", resp.StatusCode, scrubSecrets(firstLine(string(raw)), l.key))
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

// upload hosts an image through Linear's fileUpload: the API hands out a signed
// address and the headers it wants, the bytes go there without the API key.
func (l *linearTracker) upload(name string, data []byte, contentType string) (string, error) {
	var out struct {
		FileUpload struct {
			Success    bool `json:"success"`
			UploadFile *struct {
				UploadURL string `json:"uploadUrl"`
				AssetURL  string `json:"assetUrl"`
				Headers   []struct {
					Key   string `json:"key"`
					Value string `json:"value"`
				} `json:"headers"`
			} `json:"uploadFile"`
		} `json:"fileUpload"`
	}
	if err := l.do(`mutation($contentType: String!, $filename: String!, $size: Int!) { fileUpload(contentType: $contentType, filename: $filename, size: $size) { success uploadFile { uploadUrl assetUrl headers { key value } } } }`,
		map[string]any{"contentType": contentType, "filename": name, "size": len(data)}, &out); err != nil {
		return "", err
	}
	file := out.FileUpload.UploadFile
	if !out.FileUpload.Success || file == nil {
		return "", fail("Linear gave no place to upload %s", name)
	}
	req, err := http.NewRequest(http.MethodPut, file.UploadURL, bytes.NewReader(data))
	if err != nil {
		return "", fail("upload: %s", scrubSecrets(err.Error(), l.key))
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Cache-Control", "public, max-age=31536000")
	for _, h := range file.Headers {
		req.Header.Set(h.Key, h.Value)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second, Transport: linearTransport}).Do(req)
	if err != nil {
		return "", fail("upload: %s", scrubSecrets(err.Error(), l.key))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fail("upload of %s answered %d", name, resp.StatusCode)
	}
	return file.AssetURL, nil
}
