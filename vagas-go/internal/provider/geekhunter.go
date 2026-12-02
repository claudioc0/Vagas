package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"vagas-go/internal/domain"
)

// GeekHunter: o site só lista 25 vagas fixas, mas publica um sitemap com todas.
// O link já traz o nível ("...-junior-1"), então só as vagas júnior/trainee têm a
// página aberta, e apenas se ainda não estiverem no banco (known). Cada página
// traz um JobPosting em JSON-LD com data de publicação, validade e modalidade.
const (
	geekHunterSitemap   = "https://www.geekhunter.com.br/sitemap.xml"
	geekHunterMaxAge    = 45 * 24 * time.Hour
	geekHunterMaxFetch  = 60
	geekHunterWorkers   = 4
	geekHunterNoCityTag = "Local não informado"
)

var (
	// Só a variante sem prefixo de idioma (/pt/ e /en/ repetem as mesmas vagas)
	reGeekSitemapURL = regexp.MustCompile(`<loc>(https://www\.geekhunter\.com\.br/[^/<]+/jobs/[^<]+)</loc>`)
	reGeekJunior     = regexp.MustCompile(`(?i)(j[uú]nior|junior|[-_]jr[-_]|trainee)`)
	reGeekJSONLD     = regexp.MustCompile(`(?s)<script[^>]*type="application/ld\+json"[^>]*>(.*?)</script>`)
	reGeekCity       = regexp.MustCompile(`(?i)(?:presencial|h[ií]brido)\s*(?:em|-)\s*([A-Za-zÀ-ÿ ]{3,30}?)\s*[)\-]*\s*$`)
)

type GeekHunterProvider struct {
	freelanceSource
	client *http.Client
	known  map[string]bool
}

// NewGeekHunterProvider recebe os links já salvos no banco, que não precisam ser abertos de novo.
func NewGeekHunterProvider(known map[string]bool) *GeekHunterProvider {
	return &GeekHunterProvider{client: &http.Client{Timeout: 15 * time.Second}, known: known}
}

func (p *GeekHunterProvider) ID() string   { return "geekhunter" }
func (p *GeekHunterProvider) Name() string { return "GeekHunter (Vagas)" }

type geekHunterPosting struct {
	Type            string   `json:"@type"`
	Title           string   `json:"title"`
	DatePosted      string   `json:"datePosted"`
	ValidThrough    string   `json:"validThrough"`
	Description     string   `json:"description"`
	Skills          string   `json:"skills"`
	JobLocationType string   `json:"jobLocationType"`
	EmploymentType  []string `json:"employmentType"`
	Hiring          struct {
		Name string `json:"name"`
	} `json:"hiringOrganization"`
}

func (p *GeekHunterProvider) Fetch(ctx context.Context) ([]domain.Job, error) {
	sitemap, err := fetchHTML(ctx, p.client, geekHunterSitemap)
	if err != nil {
		return nil, fmt.Errorf("sitemap: %w", err)
	}
	var candidates []string
	seen := make(map[string]bool)
	for _, m := range reGeekSitemapURL.FindAllStringSubmatch(sitemap, -1) {
		u := m[1]
		prefix := strings.SplitN(strings.TrimPrefix(u, "https://www.geekhunter.com.br/"), "/", 2)[0]
		if prefix == "pt" || prefix == "en" || prefix == "es" || seen[u] || p.known[u] {
			continue
		}
		seen[u] = true
		if reGeekJunior.MatchString(u[strings.Index(u, "/jobs/"):]) {
			candidates = append(candidates, u)
		}
	}
	if len(seen) == 0 && len(p.known) == 0 {
		return nil, errors.New("nenhuma vaga reconhecida no sitemap (o formato pode ter mudado)")
	}
	if len(candidates) > geekHunterMaxFetch {
		candidates = candidates[:geekHunterMaxFetch]
	}

	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		jobs []domain.Job
		errs []error
		next int
		now  = time.Now()
	)
	for w := 0; w < geekHunterWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next >= len(candidates) || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				u := candidates[next]
				next++
				mu.Unlock()

				job, err := p.fetchJob(ctx, u, now)
				mu.Lock()
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", u, err))
				} else {
					jobs = append(jobs, job)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	// Falhas pontuais não derrubam a fonte; só avisa se nenhuma página foi lida
	if len(jobs) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return jobs, nil
}

func (p *GeekHunterProvider) fetchJob(ctx context.Context, pageURL string, now time.Time) (domain.Job, error) {
	body, err := fetchHTML(ctx, p.client, pageURL)
	if err != nil {
		return domain.Job{}, err
	}
	posting, ok := findGeekHunterPosting(body)
	if !ok {
		return domain.Job{}, errors.New("JobPosting não encontrado")
	}
	return posting.toJob(p.ID(), pageURL, now), nil
}

func findGeekHunterPosting(body string) (geekHunterPosting, bool) {
	for _, m := range reGeekJSONLD.FindAllStringSubmatch(body, -1) {
		var p geekHunterPosting
		if json.Unmarshal([]byte(m[1]), &p) == nil && p.Type == "JobPosting" {
			return p, true
		}
	}
	return geekHunterPosting{}, false
}

func (gp geekHunterPosting) toJob(source, pageURL string, now time.Time) domain.Job {
	title := cleanText(gp.Title)
	posted, _ := time.Parse("2006-01-02", gp.DatePosted)
	if posted.IsZero() {
		posted = now
	}
	valid, _ := time.Parse(time.RFC3339, gp.ValidThrough)

	// A página não informa cidade: só vagas remotas ou com cidade no título seguem como
	// presenciais; as demais ficam com um local que o filtro de Curitiba/PR rejeita.
	modality, location := domain.ModalityRemote, "Brasil"
	if !strings.Contains(gp.JobLocationType, "TELECOMMUTE") {
		modality = domain.ModalityOnSite
		if strings.Contains(strings.ToLower(title), "híbrido") {
			modality = domain.ModalityHybrid
		}
		location = geekHunterNoCityTag
		if m := reGeekCity.FindStringSubmatch(title); m != nil {
			location = strings.TrimSpace(m[1])
		}
	}

	company := cleanText(gp.Hiring.Name)
	if company == "" {
		company = "Confidencial / GeekHunter"
	}
	desc := cleanText(gp.Description)
	if gp.Skills != "" {
		desc = "Skills: " + gp.Skills + "\n" + desc
	}

	job := domain.Job{
		SourceID:    source,
		Title:       title,
		Company:     company,
		Location:    location,
		Modality:    modality,
		Seniority:   "Júnior",
		URL:         pageURL,
		Description: truncateDesc(desc),
		PublishedAt: posted,
		CollectedAt: now,
		// Vagas antigas ou vencidas são guardadas (para não serem abertas de novo), mas nunca avaliadas
		Stale: now.Sub(posted) > geekHunterMaxAge || (!valid.IsZero() && valid.Before(now)),
	}
	job.ID = job.GenerateID()
	return job
}
