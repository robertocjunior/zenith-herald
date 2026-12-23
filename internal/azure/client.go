// Package azure consulta e decide aprovações de pipelines pela API REST do Azure DevOps.
package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL  = "https://dev.azure.com"
	apiVersion      = "7.1"
	maxResponseSize = 16 << 20
)

// Situações de uma aprovação usadas pelo bot.
const (
	StatusPending  = "pending"
	StatusApproved = "approved"
	StatusRejected = "rejected"
)

// ErrNotFound indica que a aprovação não existe mais (ex.: execução excluída).
var ErrNotFound = errors.New("azure: recurso não encontrado")

// Identity é um usuário ou grupo do Azure DevOps.
type Identity struct {
	DisplayName string `json:"displayName"`
	UniqueName  string `json:"uniqueName"`
}

// Step é a parte da aprovação atribuída a um usuário ou grupo.
type Step struct {
	AssignedApprover Identity  `json:"assignedApprover"`
	ActualApprover   *Identity `json:"actualApprover"`
	Status           string    `json:"status"`
	Comment          string    `json:"comment"`
}

// Approval é uma aprovação de ambiente.
type Approval struct {
	ID               string     `json:"id"`
	Status           string     `json:"status"`
	Steps            []Step     `json:"steps"`
	BlockedApprovers []Identity `json:"blockedApprovers"`
}

// Run é uma execução de pipeline parada em uma aprovação.
type Run struct {
	ApprovalID   string
	BuildID      int
	Number       string
	Pipeline     string
	Branch       string
	RequestedFor string
	Message      string
	// URL abre a execução no navegador.
	URL string
}

// BuildResult é a situação de uma execução.
type BuildResult struct {
	Status string `json:"status"`
	Result string `json:"result"`
}

// Finished informa se a execução terminou.
func (b BuildResult) Finished() bool { return b.Status == "completed" }

// Client acessa um projeto do Azure DevOps.
type Client struct {
	baseURL string
	project string
	http    *http.Client
}

// New cria um cliente para a organização e o projeto informados.
func New(org, project string) *Client {
	return NewWithBaseURL(defaultBaseURL+"/"+url.PathEscape(org), project)
}

// NewWithBaseURL permite apontar para outro servidor (testes).
func NewWithBaseURL(baseURL, project string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		project: project,
		http: &http.Client{
			Timeout: 30 * time.Second,
			// PAT inválido redireciona para a tela de login: tratar como erro, sem seguir.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) do(ctx context.Context, pat, method, path string, query url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("azure: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path+"?"+query.Encode(), body)
	if err != nil {
		return fmt.Errorf("azure: %w", err)
	}
	req.SetBasicAuth("", pat)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("azure: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return fmt.Errorf("azure: %w", err)
	}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusFound, http.StatusNonAuthoritativeInfo, http.StatusUnauthorized:
		return errors.New("azure: PAT inválido, expirado ou bloqueado por política")
	case http.StatusForbidden:
		return errors.New("azure: PAT sem permissão para esta operação")
	default:
		var apiErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &apiErr)
		return fmt.Errorf("azure: HTTP %d: %s", resp.StatusCode, apiErr.Message)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("azure: resposta inesperada: %w", err)
	}
	return nil
}

func (c *Client) projectPath(suffix string) string {
	return "/" + url.PathEscape(c.project) + "/_apis/" + suffix
}

// AuthenticatedEmail devolve o e-mail do dono do PAT.
func (c *Client) AuthenticatedEmail(ctx context.Context, pat string) (string, error) {
	var out struct {
		AuthenticatedUser struct {
			Properties struct {
				Account struct {
					Value string `json:"$value"`
				} `json:"Account"`
			} `json:"properties"`
		} `json:"authenticatedUser"`
	}
	if err := c.do(ctx, pat, http.MethodGet, "/_apis/connectionData", url.Values{}, nil, &out); err != nil {
		return "", err
	}
	email := out.AuthenticatedUser.Properties.Account.Value
	if email == "" {
		return "", errors.New("azure: dono do PAT não informado pelo servidor")
	}
	return strings.ToLower(email), nil
}

// WaitingRuns lista as execuções em andamento que têm aprovação aberta.
func (c *Client) WaitingRuns(ctx context.Context, pat string, pipelineIDs []int) ([]Run, error) {
	ids := make([]string, len(pipelineIDs))
	for i, id := range pipelineIDs {
		ids[i] = strconv.Itoa(id)
	}
	var builds struct {
		Value []struct {
			ID           int               `json:"id"`
			BuildNumber  string            `json:"buildNumber"`
			SourceBranch string            `json:"sourceBranch"`
			RequestedFor Identity          `json:"requestedFor"`
			TriggerInfo  map[string]string `json:"triggerInfo"`
			Definition   struct {
				Name string `json:"name"`
			} `json:"definition"`
			Links struct {
				Web struct {
					Href string `json:"href"`
				} `json:"web"`
			} `json:"_links"`
		} `json:"value"`
	}
	query := url.Values{
		"api-version":  {apiVersion},
		"definitions":  {strings.Join(ids, ",")},
		"statusFilter": {"inProgress,notStarted"},
	}
	if err := c.do(ctx, pat, http.MethodGet, c.projectPath("build/builds"), query, nil, &builds); err != nil {
		return nil, fmt.Errorf("listar execuções: %w", err)
	}

	var runs []Run
	for _, b := range builds.Value {
		var timeline struct {
			Records []struct {
				ID    string `json:"id"`
				Type  string `json:"type"`
				State string `json:"state"`
			} `json:"records"`
		}
		path := c.projectPath(fmt.Sprintf("build/builds/%d/timeline", b.ID))
		err := c.do(ctx, pat, http.MethodGet, path, url.Values{"api-version": {apiVersion}}, nil, &timeline)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("ler execução %d: %w", b.ID, err)
		}
		for _, r := range timeline.Records {
			// O ID do registro Checkpoint.Approval é o próprio ID da aprovação.
			if r.Type != "Checkpoint.Approval" || r.State == "completed" {
				continue
			}
			runs = append(runs, Run{
				ApprovalID:   r.ID,
				BuildID:      b.ID,
				Number:       b.BuildNumber,
				Pipeline:     b.Definition.Name,
				Branch:       strings.TrimPrefix(b.SourceBranch, "refs/heads/"),
				RequestedFor: b.RequestedFor.DisplayName,
				Message:      b.TriggerInfo["ci.message"],
				URL:          b.Links.Web.Href,
			})
		}
	}
	return runs, nil
}

// Build lê a situação de uma execução.
func (c *Client) Build(ctx context.Context, pat string, id int) (BuildResult, error) {
	var out BuildResult
	path := c.projectPath(fmt.Sprintf("build/builds/%d", id))
	err := c.do(ctx, pat, http.MethodGet, path, url.Values{"api-version": {apiVersion}}, nil, &out)
	return out, err
}

// Approval lê uma aprovação com seus passos.
func (c *Client) Approval(ctx context.Context, pat, id string) (Approval, error) {
	var out Approval
	query := url.Values{"api-version": {apiVersion}, "$expand": {"steps"}}
	err := c.do(ctx, pat, http.MethodGet, c.projectPath("pipelines/approvals/"+url.PathEscape(id)), query, nil, &out)
	return out, err
}

// Decide aprova ou recusa em nome do dono do PAT.
func (c *Client) Decide(ctx context.Context, pat, id, status, comment string) error {
	if status != StatusApproved && status != StatusRejected {
		return fmt.Errorf("azure: decisão inválida (%q)", status)
	}
	in := []map[string]string{{"approvalId": id, "status": status, "comment": comment}}
	var out struct {
		Value []Approval `json:"value"`
	}
	err := c.do(ctx, pat, http.MethodPatch, c.projectPath("pipelines/approvals"), url.Values{"api-version": {apiVersion}}, in, &out)
	if err != nil {
		return err
	}
	if len(out.Value) != 1 || !strings.EqualFold(out.Value[0].ID, id) {
		return errors.New("azure: decisão não confirmada pelo servidor")
	}
	return nil
}
