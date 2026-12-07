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
	"vagas-go/pkg/fitscore"
)

// LinkedIn: usa a rota pública "de visitante" que o próprio site usa para listar vagas
// sem login. Não é uma API suportada e a coleta automática contraria os termos do
// LinkedIn; por isso o uso é mínimo: poucas consultas por execução (em rodízio), só
// vagas das últimas 24h, pausa entre as requisições e parada imediata ao ser limitado.
// Nunca usa login ou cookies.
//
// O filtro de modalidade (f_WT) da rota pública é ignorado pelo LinkedIn e o cartão não
// informa se a vaga é remota. Por isso a modalidade só é definida a partir do texto: do
// título/local e, para vagas novas que passam no filtro de título, da descrição completa.
const (
	linkedinSearchURL    = "https://www.linkedin.com/jobs-guest/jobs/api/seeMoreJobPostings/search"
	linkedinDetailURL    = "https://www.linkedin.com/jobs-guest/jobs/api/jobPosting/"
	linkedinPerRun       = 3
	linkedinMaxDetails   = 5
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
	reLinkedinDesc     = regexp.MustCompile(`(?s)show-more-less-html__markup[^>]*>(.*?)</div>`)
	reLinkedinCountry  = regexp.MustCompile(`(?i)^\s*(brasil|brazil)\s*$`)

	reLinkedinRemote = regexp.MustCompile(`(?i)(100%\s*remot\w*|totalmente\s+remot\w*|trabalho\s+remoto|(?:vaga|posi[cç][aã]o|modelo|regime|atua[cç][aã]o)\s+(?:de\s+trabalho\s+)?remot[oa]|\bhome\s*office\b|\bremote\b|\bremoto\b|\bremota\b|work\s+from\s+home|\banywhere\b)`)
	reLinkedinHybrid = regexp.MustCompile(`(?i)(h[ií]brid[oa]|\bhybrid\b|semipresencial|\d+\s*(?:dias?|x)\s*(?:por\s+semana\s*)?(?:presenciais?|no\s+escrit[oó]rio|na\s+empresa))`)
	reLinkedinOnsite = regexp.MustCompile(`(?i)(\bpresencial\b|\bpresenciais\b|\bon-?site\b|\bin-?office\b)`)
	reLinkedinNegate = regexp.MustCompile(`(?i)(n[aã]o|sem|nunca|dispensa|n[aã]o\s+exige|n[aã]o\s+é)\s*(?:h[aá]\s+|é\s+|ser\s+|necessidade\s+de\s+)?$`)
	reLinkedinLink   = regexp.MustCompile(`linkedin\.com/jobs/view/(?:[^/?#]*-)?(\d{6,})`)
)

// StateStore guarda pequenos estados entre execuções (ex.: LinkedIn bloqueado)
type StateStore interface {
	GetState(ctx context.Context, key string) (string, error)
	SetState(ctx context.Context, key, value string) error
}

type linkedinQuery struct {
	keywords string
	location string
}

type LinkedInProvider struct {
	freelanceSource
	client    *http.Client
	state     StateStore
	known     map[string]bool
	queries   []linkedinQuery
	pause     time.Duration
	baseURL   string
	detailURL string
	now       func() time.Time
}

// NewLinkedInProvider recebe os links já salvos, cujas páginas não são abertas de novo.
func NewLinkedInProvider(state StateStore, known map[string]bool) *LinkedInProvider {
	return &LinkedInProvider{
		client: &http.Client{Timeout: 15 * time.Second},
		state:  state,
		known:  known,
		queries: []linkedinQuery{
			{"desenvolvedor júnior", "Brazil"},
			{"software engineer junior", "Brazil"},
			{"python júnior", "Brazil"},
			{"desenvolvedor", "Curitiba, Paraná, Brasil"},
			{"analista de sistemas júnior", "Brazil"},
			{"full stack júnior", "Brazil"},
			{"analista de dados júnior", "Brazil"},
			{"inteligência artificial júnior", "Brazil"},
			{"trainee tecnologia", "Brazil"},
			{"júnior tecnologia", "Curitiba, Paraná, Brasil"},
			{"front end júnior", "Brazil"},
			{"back end júnior", "Brazil"},
			{"segurança da informação júnior", "Brazil"},
			{"cibersegurança júnior", "Brazil"},
		},
		pause:     linkedinPause,
		baseURL:   linkedinSearchURL,
		detailURL: linkedinDetailURL,
		now:       time.Now,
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
		cards    []domain.Job
		seen     = make(map[string]bool)
		fetchErr error
		okCount  int
	)
	for i, q := range batch {
		if i > 0 && !p.sleep(ctx) {
			return nil, ctx.Err()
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
			// A mesma vaga pode repetir entre buscas e ser republicada com outro número
			key := strings.ToLower(j.Company + "|" + j.Title + "|" + j.Location)
			if seen[j.URL] || seen[key] || p.known[j.URL] {
				continue
			}
			seen[j.URL], seen[key] = true, true
			cards = append(cards, j)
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

	return p.withDetails(ctx, cards), nil
}

// withDetails abre a página das vagas novas que passam no filtro de título, para ler a
// descrição e definir a modalidade. As demais seguem como estão (serão descartadas pelo
// scorer). Vagas que ficam sem detalhe (limite por execução ou falha) não são devolvidas,
// para serem tentadas de novo na próxima execução.
func (p *LinkedInProvider) withDetails(ctx context.Context, cards []domain.Job) []domain.Job {
	var out []domain.Job
	fetched, stop := 0, false
	for _, j := range cards {
		if !worthLinkedInDetail(j) {
			out = append(out, j)
			continue
		}
		if stop || fetched >= linkedinMaxDetails {
			continue
		}
		if fetched > 0 && !p.sleep(ctx) {
			break
		}
		fetched++
		desc, err := p.fetchDescription(ctx, j.URL)
		if err != nil {
			if errors.Is(err, errLinkedinLimited) {
				stop = true
			}
			continue
		}
		j.Description = truncateDesc(desc)
		j.Modality = classifyLinkedInModality(j.Title, j.Location, desc)
		out = append(out, j)
	}
	return out
}

// worthLinkedInDetail diz se o título já passa no filtro de perfil (ignorando local e modalidade)
func worthLinkedInDetail(j domain.Job) bool {
	probe := j
	probe.Modality, probe.Location = domain.ModalityRemote, "Brasil"
	score, _, _ := fitscore.Evaluate(&probe)
	return score > 0
}

func (p *LinkedInProvider) sleep(ctx context.Context) bool {
	select {
	case <-time.After(p.pause):
		return true
	case <-ctx.Done():
		return false
	}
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

func (p *LinkedInProvider) get(ctx context.Context, u string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) VagasHunter/1.0")
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9")

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests, http.StatusForbidden, 999:
		return "", fmt.Errorf("%w (status %d)", errLinkedinLimited, resp.StatusCode)
	default:
		return "", fmt.Errorf("linkedin status %d", resp.StatusCode)
	}
	buf := new(strings.Builder)
	if _, err := bufCopy(buf, resp.Body, 4<<20); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func (p *LinkedInProvider) search(ctx context.Context, q linkedinQuery) ([]domain.Job, error) {
	params := url.Values{
		"keywords": {q.keywords},
		"location": {q.location},
		"f_TPR":    {"r86400"}, // últimas 24h
		"sortBy":   {"DD"},     // mais recentes primeiro
		"start":    {"0"},
	}
	body, err := p.get(ctx, p.baseURL+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	return parseLinkedInCards(body, p.now()), nil
}

func (p *LinkedInProvider) fetchDescription(ctx context.Context, jobURL string) (string, error) {
	m := reLinkedinLink.FindStringSubmatch(jobURL)
	if m == nil {
		return "", errors.New("número da vaga não encontrado")
	}
	body, err := p.get(ctx, p.detailURL+m[1])
	if err != nil {
		return "", err
	}
	d := reLinkedinDesc.FindStringSubmatch(body)
	if d == nil {
		return "", errors.New("descrição não encontrada")
	}
	return cleanText(d[1]), nil
}

// classifyLinkedInModality define a modalidade pelo texto. Híbrido/presencial declarados
// valem mais do que menções a "remoto"; sem nenhuma pista, vaga com cidade é tratada como
// presencial (o filtro só aceita Curitiba/PR) e vaga só com o país fica indefinida.
func classifyLinkedInModality(title, location, desc string) domain.Modality {
	head := title + " " + location
	switch {
	case reLinkedinHybrid.MatchString(head):
		return domain.ModalityHybrid
	case reLinkedinRemote.MatchString(head):
		return domain.ModalityRemote
	case reLinkedinHybrid.MatchString(desc):
		return domain.ModalityHybrid
	case hasAffirmed(reLinkedinOnsite, desc):
		return domain.ModalityOnSite
	case reLinkedinRemote.MatchString(desc):
		return domain.ModalityRemote
	}
	if location == "" || reLinkedinCountry.MatchString(location) {
		return domain.ModalityUnknown
	}
	return domain.ModalityOnSite
}

// hasAffirmed procura o padrão ignorando menções negadas ("não é presencial", "sem ... presencial")
func hasAffirmed(re *regexp.Regexp, text string) bool {
	for _, loc := range re.FindAllStringIndex(text, -1) {
		start := loc[0] - 25
		if start < 0 {
			start = 0
		}
		if !reLinkedinNegate.MatchString(text[start:loc[0]]) {
			return true
		}
	}
	return false
}

func parseLinkedInCards(body string, now time.Time) []domain.Job {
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

		mod := classifyLinkedInModality(title, location, "")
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
