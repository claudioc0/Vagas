package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"vagas-go/internal/domain"
)

// LinkedIn: usa a rota pública "de visitante" que o próprio site usa para listar vagas
// sem login. Não é uma API suportada e a coleta automática contraria os termos do
// LinkedIn; por isso o uso é mínimo: poucas consultas por execução (em rodízio), só
// vagas das últimas 24h, pausa entre as requisições e parada imediata ao ser limitado.
// Nunca usa login ou cookies.
const (
	linkedinSearchURL    = "https://www.linkedin.com/jobs-guest/jobs/api/seeMoreJobPostings/search"
	linkedinPerRun       = 3
	linkedinPause        = 3 * time.Second
	linkedinBlockedState = "linkedin_bloqueado_desde"
	// Intervalo entre execuções do radar, usado só para girar as consultas
	linkedinRunEvery = 15 * time.Minute
)

var (
	reLinkedinID       = regexp.MustCompile(`urn:li:jobPosting:(\d+)`)
	reLinkedinTitle    = regexp.MustCompile(`(?s)base-search-card__title">(.*?)</h3>`)
	reLinkedinCompany  = regexp.MustCompile(`(?s)base-search-card__subtitle">(.*?)</h4>`)
	reLinkedinLocation = regexp.MustCompile(`(?s)job-search-card__location">(.*?)</span>`)
	reLinkedinDate     = regexp.MustCompile(`<time[^>]*datetime="([^"]+)"`)
	reLinkedinRemote   = regexp.MustCompile(`(?i)\b(remot[oa]|remote|home\s*office|anywhere)\b`)
)

// StateStore guarda pequenos estados entre execuções (ex.: LinkedIn bloqueado)
type StateStore interface {
	GetState(ctx context.Context, key string) (string, error)
	SetState(ctx context.Context, key, value string) error
}

type linkedinQuery struct {
	keywords string
	location string
	remote   bool // f_WT=2
}

type LinkedInProvider struct {
	freelanceSource
	client  *http.Client
	state   StateStore
	queries []linkedinQuery
	pause   time.Duration
	baseURL string
	now     func() time.Time
}

func NewLinkedInProvider(state StateStore) *LinkedInProvider {
	return &LinkedInProvider{
		client: &http.Client{Timeout: 15 * time.Second},
		state:  state,
		queries: []linkedinQuery{
			{"desenvolvedor júnior", "Brazil", true},
			{"software engineer junior", "Brazil", true},
			{"python júnior", "Brazil", true},
			{"desenvolvedor", "Curitiba, Paraná, Brasil", false},
			{"analista de sistemas júnior", "Brazil", true},
			{"full stack júnior", "Brazil", true},
			{"analista de dados júnior", "Brazil", true},
			{"inteligência artificial júnior", "Brazil", true},
			{"trainee tecnologia", "Brazil", true},
			{"júnior tecnologia", "Curitiba, Paraná, Brasil", false},
			{"front end júnior", "Brazil", true},
			{"back end júnior", "Brazil", true},
		},
		pause:   linkedinPause,
		baseURL: linkedinSearchURL,
		now:     time.Now,
	}
}

func (p *LinkedInProvider) ID() string   { return "linkedin" }
func (p *LinkedInProvider) Name() string { return "LinkedIn (Vagas)" }

// errLinkedinLimited indica 429/403/999: o LinkedIn está limitando os acessos
var errLinkedinLimited = errors.New("limitado pelo LinkedIn")

func (p *LinkedInProvider) Fetch(ctx context.Context) ([]domain.Job, error) {
	blocked := false
	if p.state != nil {
		if v, err := p.state.GetState(ctx, linkedinBlockedState); err == nil && v != "" {
			blocked = true
		}
	}

	batch := p.currentBatch()
	if blocked {
		batch = batch[:1] // sonda: uma única consulta até o acesso voltar
	}

	var (
		jobs     []domain.Job
		seen     = make(map[string]bool)
		fetchErr error
		okCount  int
	)
	for i, q := range batch {
		if i > 0 {
			select {
			case <-time.After(p.pause):
			case <-ctx.Done():
				return jobs, ctx.Err()
			}
		}
		found, err := p.search(ctx, q)
		if err != nil {
			fetchErr = err
			if errors.Is(err, errLinkedinLimited) {
				break
			}
			continue
		}
		okCount++
		for _, j := range found {
			if !seen[j.URL] {
				seen[j.URL] = true
				jobs = append(jobs, j)
			}
		}
	}

	switch {
	case okCount > 0 && blocked:
		// acesso voltou
		if p.state != nil {
			_ = p.state.SetState(ctx, linkedinBlockedState, "")
		}
	case okCount == 0 && fetchErr != nil && errors.Is(fetchErr, errLinkedinLimited):
		if blocked {
			fmt.Printf("  [LinkedIn] ainda limitado; nova tentativa na próxima execução\n")
			return nil, nil // já avisado; não repete o aviso a cada execução
		}
		if p.state != nil {
			_ = p.state.SetState(ctx, linkedinBlockedState, p.now().Format(time.RFC3339))
		}
		return nil, fmt.Errorf("LinkedIn limitou os acessos (%v); novas tentativas continuam, sem repetir este aviso", fetchErr)
	case okCount == 0 && fetchErr != nil:
		return nil, fetchErr
	}
	return jobs, nil
}

// currentBatch escolhe as consultas desta execução, girando entre as execuções
func (p *LinkedInProvider) currentBatch() []linkedinQuery {
	cycles := (len(p.queries) + linkedinPerRun - 1) / linkedinPerRun
	slot := int(p.now().Unix()/int64(linkedinRunEvery/time.Second)) % cycles
	start := slot * linkedinPerRun
	end := start + linkedinPerRun
	if end > len(p.queries) {
		end = len(p.queries)
	}
	return p.queries[start:end]
}

func (p *LinkedInProvider) search(ctx context.Context, q linkedinQuery) ([]domain.Job, error) {
	params := url.Values{
		"keywords": {q.keywords},
		"location": {q.location},
		"f_TPR":    {"r86400"}, // últimas 24h
		"sortBy":   {"DD"},     // mais recentes primeiro
		"start":    {"0"},
	}
	if q.remote {
		params.Set("f_WT", "2")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) VagasHunter/1.0")
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests, http.StatusForbidden, 999:
		return nil, fmt.Errorf("%w (status %d)", errLinkedinLimited, resp.StatusCode)
	default:
		return nil, fmt.Errorf("linkedin status %d", resp.StatusCode)
	}

	buf := new(strings.Builder)
	if _, err := bufCopy(buf, resp.Body, 4<<20); err != nil {
		return nil, err
	}
	return parseLinkedInCards(buf.String(), q.remote, p.now()), nil
}

func parseLinkedInCards(body string, remoteSearch bool, now time.Time) []domain.Job {
	var jobs []domain.Job
	for _, card := range strings.Split(body, "<li>")[1:] {
		idM := reLinkedinID.FindStringSubmatch(card)
		titleM := reLinkedinTitle.FindStringSubmatch(card)
		if idM == nil || titleM == nil {
			continue
		}
		title := cleanText(titleM[1])
		company := "Confidencial / LinkedIn"
		if m := reLinkedinCompany.FindStringSubmatch(card); m != nil {
			if c := cleanText(m[1]); c != "" {
				company = c
			}
		}
		location := ""
		if m := reLinkedinLocation.FindStringSubmatch(card); m != nil {
			location = cleanText(m[1])
		}
		published := now
		if m := reLinkedinDate.FindStringSubmatch(card); m != nil {
			if t, err := time.Parse("2006-01-02", m[1]); err == nil {
				published = t.Add(12 * time.Hour)
			}
		}

		// A busca remota já filtra por modalidade; nas demais, só o texto indica remoto.
		mod := domain.ModalityOnSite
		if remoteSearch || reLinkedinRemote.MatchString(title) || reLinkedinRemote.MatchString(location) {
			mod = domain.ModalityRemote
		}
		if location == "" {
			location = "Brasil"
		}

		job := domain.Job{
			SourceID:    "linkedin",
			Title:       title,
			Company:     company,
			Location:    location,
			Modality:    mod,
			URL:         "https://www.linkedin.com/jobs/view/" + idM[1],
			PublishedAt: published,
			CollectedAt: now,
		}
		job.ID = job.GenerateID()
		jobs = append(jobs, job)
	}
	return jobs
}
