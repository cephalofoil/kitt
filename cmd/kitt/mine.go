package main

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Your pull requests: the open ones you opened, are assigned or are asked to
// review, on any repo on GitHub. The board lists those no lane holds, so work
// that has no lane, or lives in a repo kitt does not know, is not lost.

// minePR is one of them: why it is yours (author, assigned, review), and the
// registered repo it belongs to ("" when kitt does not know the repo).
type minePR struct {
	PR   *PR
	Why  string
	Repo string
	// Linked is its ticket, as on LaneView.
	Linked *linkedTicket
	Kin    *ticketKin
}

type mineCache struct {
	at   time.Time
	me   string
	list []minePR
	ok   bool
}

var (
	mineMu  sync.Mutex
	mineNow mineCache
)

const mineQuery = `query {
  viewer { login }
  author: search(query: "is:pr is:open archived:false author:@me", type: ISSUE, first: 50) { nodes { ...pr } }
  assignee: search(query: "is:pr is:open archived:false assignee:@me", type: ISSUE, first: 50) { nodes { ...pr } }
  review: search(query: "is:pr is:open archived:false review-requested:@me", type: ISSUE, first: 50) { nodes { ...pr } }
}
fragment pr on PullRequest {
  number title url isDraft headRefName baseRefName reviewDecision mergeable
  repository { nameWithOwner }
  author { login }
  commits(last: 1) { nodes { commit { statusCheckRollup { state contexts(first: 100) { totalCount nodes {
    ... on CheckRun { name status conclusion startedAt checkSuite { workflowRun { workflow { name } } } }
    ... on StatusContext { context state startedAt: createdAt }
  } } } } } }
  closingIssuesReferences(first: 5) { nodes { number url } }
  reviewRequests(first: 10) { nodes { requestedReviewer { ... on User { login } ... on Team { slug } } } }
}`

// myPRs reads your open pull requests across GitHub, kept for maxAge: one
// GraphQL call for all three lists. ok is false when GitHub did not answer
// (the last list read is kept).
func myPRs(maxAge time.Duration) (me string, list []minePR, ok bool) {
	mineMu.Lock()
	defer mineMu.Unlock()
	if !mineNow.at.IsZero() && time.Since(mineNow.at) < maxAge {
		return mineNow.me, mineNow.list, mineNow.ok
	}
	out, err := runTimeout("", 25*time.Second, "gh", "api", "graphql", "-f", "query="+mineQuery)
	if err != nil {
		mineNow.at, mineNow.ok = time.Now(), false
		return mineNow.me, mineNow.list, false
	}
	me, list, err = parseMine([]byte(out))
	if err != nil {
		mineNow.at, mineNow.ok = time.Now(), false
		return mineNow.me, mineNow.list, false
	}
	mineNow = mineCache{at: time.Now(), me: me, list: list, ok: true}
	return me, list, true
}

type mineRollup struct {
	State    string `json:"state"`
	Contexts struct {
		Total int `json:"totalCount"`
		Nodes []struct {
			prCheck
			Suite struct {
				Run struct {
					Workflow struct {
						Name string `json:"name"`
					} `json:"workflow"`
				} `json:"workflowRun"`
			} `json:"checkSuite"`
		} `json:"nodes"`
	} `json:"contexts"`
}

// checks is GitHub's own word for the checks, but for a failure: GitHub counts
// the runs a later one replaced, so the newest ones say whether it still stands.
func (r mineRollup) checks() string {
	word := map[string]string{"SUCCESS": "pass", "FAILURE": "fail", "ERROR": "fail", "PENDING": "running", "EXPECTED": "running"}[r.State]
	nodes := r.Contexts.Nodes
	// More checks than were read: the failure may be among the others.
	if word != "fail" || len(nodes) == 0 || r.Contexts.Total > len(nodes) {
		return word
	}
	list := make([]prCheck, len(nodes))
	for i, n := range nodes {
		list[i] = n.prCheck
		list[i].Workflow = n.Suite.Run.Workflow.Name
	}
	return checksOf(list)
}

type mineNode struct {
	Number   int    `json:"number"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Draft    bool   `json:"isDraft"`
	Branch   string `json:"headRefName"`
	Base     string `json:"baseRefName"`
	Review   string `json:"reviewDecision"`
	Merge    string `json:"mergeable"`
	RepoInfo struct {
		Name string `json:"nameWithOwner"`
	} `json:"repository"`
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				Rollup *mineRollup `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	Asked struct {
		Nodes []struct {
			Who struct {
				Login string `json:"login"`
				Slug  string `json:"slug"`
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Closes struct {
		Nodes []issueRef `json:"nodes"`
	} `json:"closingIssuesReferences"`
}

// parseMine reads the GraphQL answer: each PR once, as the first list it is
// in says (yours before assigned before review), in that order.
func parseMine(data []byte) (string, []minePR, error) {
	var res struct {
		Data struct {
			Viewer struct {
				Login string `json:"login"`
			} `json:"viewer"`
			Author   struct{ Nodes []mineNode } `json:"author"`
			Assignee struct{ Nodes []mineNode } `json:"assignee"`
			Review   struct{ Nodes []mineNode } `json:"review"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return "", nil, err
	}
	seen := map[string]bool{}
	var out []minePR
	add := func(nodes []mineNode, why string) {
		for _, n := range nodes {
			if n.Number == 0 || n.RepoInfo.Name == "" {
				continue
			}
			key := n.RepoInfo.Name + "#" + strconv.Itoa(n.Number)
			if seen[key] {
				continue
			}
			seen[key] = true
			pr := &PR{Number: n.Number, Title: n.Title, State: "OPEN", Draft: n.Draft, Branch: n.Branch, Base: n.Base, Author: n.Author.Login,
				Review: n.Review, Conflicts: n.Merge == "CONFLICTING", Repo: n.RepoInfo.Name, URL: n.URL, Closes: n.Closes.Nodes}
			if len(n.Commits.Nodes) > 0 && n.Commits.Nodes[0].Commit.Rollup != nil {
				pr.Checks = n.Commits.Nodes[0].Commit.Rollup.checks()
			}
			for _, a := range n.Asked.Nodes {
				if name := a.Who.Login + a.Who.Slug; name != "" {
					pr.Reviewers = append(pr.Reviewers, name)
				}
			}
			out = append(out, minePR{PR: pr, Why: why})
		}
	}
	add(res.Data.Author.Nodes, "author")
	add(res.Data.Assignee.Nodes, "assigned")
	add(res.Data.Review.Nodes, "review")
	return res.Data.Viewer.Login, out, nil
}

var slugRe = regexp.MustCompile(`github\.com[:/]+([^/\s]+)/([^/\s]+?)(\.git)?/?$`)

var (
	slugMu   sync.Mutex
	slugByID = map[string]string{}
)

// repoSlug is the GitHub repo (owner/name, lower case) of a checkout, for
// comparing; remoteSlug as the remote writes it, for an address.
func repoSlug(path string) string { return strings.ToLower(remoteSlug(path)) }

// remoteSlug reads the origin remote: no network.
func remoteSlug(path string) string {
	slugMu.Lock()
	defer slugMu.Unlock()
	if s, ok := slugByID[path]; ok {
		return s
	}
	out, err := runTimeout(path, 5*time.Second, "git", "remote", "get-url", "origin")
	slug := ""
	if err == nil {
		slug = slugIn(strings.TrimSpace(out))
	}
	slugByID[path] = slug
	return slug
}

func slugOf(remote string) string { return strings.ToLower(slugIn(remote)) }

func slugIn(remote string) string {
	m := slugRe.FindStringSubmatch(remote)
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}
