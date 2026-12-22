// Package api provides a typed HTTP client for the AISDLC.DEV backend (`aisdlc-api`).
package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// Client communicates with `aisdlc-api`.
type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	// SlowNotice gets one line when a request takes longer than SlowAfter (a hosted API scaled to zero is starting up),
	// so a wait does not look like a hang. Nil: silent.
	SlowNotice io.Writer
	SlowAfter  time.Duration
	noticed    atomic.Bool
}

// NewClient creates a new API client.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTPClient: &http.Client{
			// A staging API scaled to zero can take a minute or more to start
			Timeout: 120 * time.Second,
		},
		SlowNotice: os.Stderr,
		SlowAfter:  3 * time.Second,
	}
}

// do sends a request, printing the SlowNotice line once if the server is slow to answer.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	if c.SlowNotice == nil || c.noticed.Load() {
		return c.HTTPClient.Do(req)
	}
	timer := time.AfterFunc(c.SlowAfter, func() {
		c.noticed.Store(true)
		fmt.Fprintf(c.SlowNotice, "Waiting for %s (it may be starting up; this can take a minute)...\n", req.URL.Host)
	})
	defer timer.Stop()
	return c.HTTPClient.Do(req)
}

type DevLoginResponse struct {
	Token string `json:"token"`
	User  struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user"`
}

type CLIStartResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresAt       string `json:"expires_at"`
}

type CLIPollResponse struct {
	Status string `json:"status"`
	Token  string `json:"token,omitempty"`
	User   *struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user,omitempty"`
}

type StartSessionRequest struct {
	MissionID string `json:"mission_id"`
	Stack     string `json:"stack"`
	Level     string `json:"level"`
	Skin      string `json:"skin"`
	Mode      string `json:"mode"`
}

type StartSessionResponse struct {
	SessionID  string `json:"session_id"`
	InstanceID string `json:"instance_id"`
	MissionID  string `json:"mission_id"`
	Stack      string `json:"stack"`
	Level      string `json:"level"`
	Skin       string `json:"skin"`
	Mode       string `json:"mode"`
	BaseCommit string `json:"base_commit"`
	StartedAt  string `json:"started_at"`
	Bundle     struct {
		URL       string `json:"url"`
		SHA256    string `json:"sha256"`
		ExpiresAt string `json:"expires_at"`
	} `json:"bundle"`
	ImagePull *ImagePull `json:"image_pull"`
	Briefing  *Briefing  `json:"briefing"`
}

// ImagePull is the session's pull-only login to the learner registry, nil where the environment has none.
// The CLI never prints or stores Password; Docker keeps it after `docker login`.
type ImagePull struct {
	Registry  string `json:"registry"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	ExpiresAt string `json:"expires_at"`
	// Rewrite: compose images under From are pulled from To instead (same name and digest)
	Rewrite struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"rewrite"`
}

// Briefing is the rendered mission briefing (aisdlc-schemas `runtime/briefing` 0.1). Nil when the skin has none.
type Briefing struct {
	SchemaVersion string           `json:"schema_version"`
	InstanceID    string           `json:"instance_id"`
	Skin          string           `json:"skin"`
	Level         string           `json:"level"`
	Title         string           `json:"title"`
	Body          string           `json:"body"`
	Assignment    string           `json:"assignment"`
	Orientation   string           `json:"orientation,omitempty"`
	Contact       *BriefingContact `json:"contact,omitempty"`
}

type BriefingContact struct {
	RoleSlot string `json:"role_slot"`
	Name     string `json:"name"`
	Title    string `json:"title"`
}

// LearnerReport holds the fields of aisdlc-schemas `runtime/learner-report` that `aisdlc report` prints.
type LearnerReport struct {
	SubmissionID string `json:"submission_id"`
	InstanceID   string `json:"instance_id"`
	Mode         string `json:"mode"`
	Headline     struct {
		Score       float64 `json:"score"`
		Capped      bool    `json:"capped"`
		CapKind     string  `json:"cap_kind"`
		CapReason   string  `json:"cap_reason"`
		Provisional bool    `json:"provisional"`
	} `json:"headline"`
	Attributes []struct {
		ID       string  `json:"id"`
		Name     string  `json:"name"`
		Layer    string  `json:"layer"`
		Score    float64 `json:"score"`
		Observed bool    `json:"observed"`
		Summary  string  `json:"summary"`
	} `json:"attributes"`
	Findings []struct {
		Title    string `json:"title"`
		Claim    string `json:"claim"`
		Severity string `json:"severity"`
	} `json:"findings"`
	NotObserved []struct {
		Criterion string `json:"criterion"`
		Reason    string `json:"reason"`
	} `json:"not_observed"`
	Coaching []struct {
		Text string `json:"text"`
	} `json:"coaching"`
	NextPractice string `json:"next_practice"`
	// How the learner worked with the agent
	Workflow *struct {
		Observed bool   `json:"observed"`
		Summary  string `json:"summary"`
	} `json:"workflow"`
}

type SessionDetails struct {
	Briefing *Briefing `json:"briefing"`
}

type AskRequest struct {
	Question       string   `json:"question"`
	RoleSlot       string   `json:"role_slot,omitempty"`
	AskedVia       string   `json:"asked_via"`
	AskedBy        string   `json:"asked_by"`
	AskedBySignals []string `json:"asked_by_signals"`
}

type AskResponse struct {
	QAID         string `json:"qa_id"`
	TS           string `json:"ts"`
	RoleSlot     string `json:"role_slot"`
	PersonaName  string `json:"persona_name"`
	PersonaTitle string `json:"persona_title"`
	Skin         string `json:"skin"`
	Question     string `json:"question"`
	Answer       string `json:"answer"`
	AskedVia     string `json:"asked_via"`
	AskedBy      string `json:"asked_by"`
}

type HintRequest struct {
	Level *int `json:"level,omitempty"`
}

type HintResponse struct {
	TS    string `json:"ts"`
	Level int    `json:"level"`
	Text  string `json:"text"`
}

type TranscriptUpload struct {
	Agent              string `json:"agent"`
	Format             string `json:"format"`
	Consent            bool   `json:"consent"`
	RedactionPreviewed bool   `json:"redaction_previewed"`
	Content            string `json:"content"`
}

type SimActivityLogUpload struct {
	Consent bool   `json:"consent"`
	Content string `json:"content"`
}

type CreateSubmissionRequest struct {
	SessionID      string                `json:"session_id"`
	HeadCommit     string                `json:"head_commit"`
	Patch          string                `json:"patch"`
	SolutionMD     *string               `json:"solution_md"`
	CLIVersion     string                `json:"cli_version"`
	Transcripts    []TranscriptUpload    `json:"transcripts"`
	SimActivityLog *SimActivityLogUpload `json:"sim_activity_log,omitempty"`
}

type DebriefQuestion struct {
	Number   int    `json:"number"`
	Question string `json:"question"`
}

type CreateSubmissionResponse struct {
	SubmissionID     string            `json:"submission_id"`
	JobID            string            `json:"job_id"`
	Status           string            `json:"status"`
	SubmittedAt      string            `json:"submitted_at"`
	DebriefQuestions []DebriefQuestion `json:"debrief_questions"`
}

type DebriefAnswer struct {
	Number int    `json:"question_number"`
	Answer string `json:"answer"`
}

func (c *Client) doJSON(method, path string, reqBody, respBody any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}
	url := c.BaseURL + path
	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("http %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errPayload struct {
			Detail any `json:"detail"`
		}
		if json.Unmarshal(raw, &errPayload) == nil && errPayload.Detail != nil {
			return fmt.Errorf("API %d: %v", resp.StatusCode, errPayload.Detail)
		}
		return fmt.Errorf("API %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	if respBody != nil {
		if err := json.Unmarshal(raw, respBody); err != nil {
			return fmt.Errorf("decode response from %s: %w", path, err)
		}
	}
	return nil
}

func (c *Client) DevLogin(email, name string) (*DevLoginResponse, error) {
	var out DevLoginResponse
	err := c.doJSON(http.MethodPost, "/v1/auth/dev-login", map[string]string{
		"email": email,
		"name":  name,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) StartCLILogin() (*CLIStartResponse, error) {
	var out CLIStartResponse
	if err := c.doJSON(http.MethodPost, "/v1/auth/cli/start", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PollCLILogin(deviceCode string) (*CLIPollResponse, error) {
	var out CLIPollResponse
	if err := c.doJSON(http.MethodGet, "/v1/auth/cli/poll/"+deviceCode, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) StartSession(req StartSessionRequest) (*StartSessionResponse, error) {
	var out StartSessionResponse
	if err := c.doJSON(http.MethodPost, "/v1/sessions/start", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// JoinSession returns the start payload of a session created elsewhere (a browser-mode workspace).
func (c *Client) JoinSession(sessionID string) (*StartSessionResponse, error) {
	var out StartSessionResponse
	if err := c.doJSON(http.MethodPost, "/v1/sessions/"+sessionID+"/join", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RenewImagePull issues new learner registry credentials for the session (`aisdlc images`).
func (c *Client) RenewImagePull(sessionID string) (*ImagePull, error) {
	var out struct {
		ImagePull *ImagePull `json:"image_pull"`
	}
	if err := c.doJSON(http.MethodPost, "/v1/sessions/"+sessionID+"/image-pull", map[string]any{}, &out); err != nil {
		return nil, err
	}
	if out.ImagePull == nil {
		return nil, fmt.Errorf("the API returned no image credentials")
	}
	return out.ImagePull, nil
}

// GetSession returns the session details, including the mission briefing.
func (c *Client) GetSession(sessionID string) (*SessionDetails, error) {
	var out SessionDetails
	if err := c.doJSON(http.MethodGet, "/v1/sessions/"+sessionID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DownloadBundle fetches the signed bundle URL and verifies its SHA-256 digest.
func (c *Client) DownloadBundle(bundleURL, expectedSHA256 string) ([]byte, string, error) {
	targetURL := bundleURL
	if strings.HasPrefix(bundleURL, "/") {
		targetURL = c.BaseURL + bundleURL
	}
	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, "", fmt.Errorf("download bundle: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("bundle download failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	sum := sha256.Sum256(data)
	actualSHA := hex.EncodeToString(sum[:])

	headerSHA := strings.TrimSpace(resp.Header.Get("X-Content-SHA256"))
	if headerSHA != "" && !strings.EqualFold(headerSHA, actualSHA) {
		return nil, "", fmt.Errorf("bundle SHA-256 mismatch vs header: got %s, header %s", actualSHA, headerSHA)
	}
	if expectedSHA256 != "" && !strings.EqualFold(expectedSHA256, actualSHA) {
		return nil, "", fmt.Errorf("bundle SHA-256 mismatch vs session metadata: got %s, expected %s", actualSHA, expectedSHA256)
	}
	return data, actualSHA, nil
}

func (c *Client) Ask(sessionID string, req AskRequest) (*AskResponse, error) {
	var out AskResponse
	if err := c.doJSON(http.MethodPost, "/v1/sessions/"+sessionID+"/ask", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Hint(sessionID string, req HintRequest) (*HintResponse, error) {
	var out HintResponse
	if err := c.doJSON(http.MethodPost, "/v1/sessions/"+sessionID+"/hint", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Submit(req CreateSubmissionRequest) (*CreateSubmissionResponse, error) {
	var out CreateSubmissionResponse
	if err := c.doJSON(http.MethodPost, "/v1/submissions", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SubmitDebrief(submissionID string, answers []DebriefAnswer) (map[string]any, error) {
	var out map[string]any
	err := c.doJSON(http.MethodPost, "/v1/submissions/"+submissionID+"/debrief", map[string]any{
		"answers": answers,
	}, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) GetReport(submissionID string) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(http.MethodGet, "/v1/submissions/"+submissionID+"/report", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}
