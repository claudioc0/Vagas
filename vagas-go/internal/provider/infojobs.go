package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"vagas-go/internal/domain"
)

// InfoJobs: páginas de busca renderizadas no servidor (o robots.txt não restringe).
// Só a primeira página de cada busca é acessível (~20 vagas), então são várias buscas
// curtas, cada uma em duas versões: geral e home office. O cartão traz data, local,
// tipo (Presencial/Home office) e um trecho da descrição.
const (
	infoJobsBase   = "https://www.infojobs.com.br/"
	infoJobsMaxAge = 30 * 24 * time.Hour
)

var (
	reInfoJobsTitle    = regexp.MustCompile(`(?s)js_vacancyTitle">\s*(.*?)\s*</h2>`)
	reInfoJobsHref     = regexp.MustCompile(`data-href="(/vaga-de-[^"]+)"`)
	reInfoJobsDate     = regexp.MustCompile(`js_date" data-value="([^"]+)"`)
	reInfoJobsCompany  = regexp.MustCompile(`(?s)<div class="text-body">(.*?)</div>\s*</div>`)
	reInfoJobsLocation = regexp.MustCompile(`(?s)<div class="mb-8">\s*([^<]+?)\s*<span hidden class="js_divUserVagaDistance">`)
	reInfoJobsNoise    = regexp.MustCompile(`(?s)<script.*?</script>|<svg.*?</svg>|\s(?:data-bs-title|title|onclick)="[^"]*"`)
	reInfoJobsMode     = regexp.MustCompile(`(?i)\b(home office|h[ií]brido|semipresencial|presencial)\b`)
	reInfoJobsPcD      = regexp.MustCompile(`(?i)\bPcD\b`)
)

// Horário de Brasília (sem horário de verão desde 2019)
var brasilia = time.FixedZone("BRT", -3*60*60)

type InfoJobsProvider struct {
	freelanceSource
	client *http.Client
	terms  []string
}

func NewInfoJobsProvider() *InfoJobsProvider {
	return &InfoJobsProvider{
		client: &http.Client{Timeout: 15 * time.Second},
		terms: []string{
			"desenvolvedor-junior", "programador-junior", "analista-de-sistemas-junior",
			"analista-desenvolvedor-junior", "engenheiro-de-software-junior", "full-stack-junior",
			"front-end-junior", "back-end-junior", "analista-de-dados-junior", "trainee-ti",
			"analista-de-seguranca-da-informacao-junior",
		},
	}
}

func (p *InfoJobsProvider) ID() string   { return "infojobs" }
func (p *InfoJobsProvider) Name() string { return "InfoJobs (Vagas)" }

func (p *InfoJobsProvider) Fetch(ctx context.Context) ([]domain.Job, error) {
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		all   []domain.Job
		errs  []error
		seen  = make(map[string]bool)
		limit = make(chan struct{}, 3)
		now   = time.Now()
	)
	for _, term := range p.terms {
		for _, remote := range []bool{false, true} {
			path := "vagas-de-emprego-" + term
			if remote {
				path += "-home-office"
			}
			wg.Add(1)
			go func(path string, remote bool) {
				defer wg.Done()
				select {
				case limit <- struct{}{}:
					defer func() { <-limit }()
				case <-ctx.Done():
					return
				}
				body, status, err := p.get(ctx, infoJobsBase+path+".aspx")
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					errs = append(errs, fmt.Errorf("%s: %w", path, err))
				case status == http.StatusNotFound:
					// termo sem resultados
				default:
					for _, j := range parseInfoJobs(body, remote, now) {
						if !seen[j.URL] {
							seen[j.URL] = true
							all = append(all, j)
						}
					}
				}
			}(path, remote)
		}
	}
	wg.Wait()
	return all, errors.Join(errs...)
}

func (p *InfoJobsProvider) get(ctx context.Context, u string) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) VagasHunter/1.0")
	req.Header.Set("Accept", "text/html,*/*")
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", resp.StatusCode, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, fmt.Errorf("infojobs status %d", resp.StatusCode)
	}
	buf := new(strings.Builder)
	if _, err := bufCopy(buf, resp.Body, 8<<20); err != nil {
		return "", resp.StatusCode, err
	}
	return buf.String(), resp.StatusCode, nil
}

func parseInfoJobs(body string, remoteSearch bool, now time.Time) []domain.Job {
	var jobs []domain.Job
	for _, card := range strings.Split(body, "js_rowCard")[1:] {
		titleM := reInfoJobsTitle.FindStringSubmatch(card)
		hrefM := reInfoJobsHref.FindStringSubmatch(card)
		if titleM == nil || hrefM == nil {
			continue
		}
		card = reInfoJobsNoise.ReplaceAllString(card, "")

		published := now
		if m := reInfoJobsDate.FindStringSubmatch(card); m != nil {
			if t, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], brasilia); err == nil {
				published = t
			}
		}
		if now.Sub(published) > infoJobsMaxAge {
			continue
		}

		company := "Confidencial / InfoJobs"
		if m := reInfoJobsCompany.FindStringSubmatch(card); m != nil {
			if c := cleanText(m[1]); c != "" {
				company = c
			}
		}
		location := "Brasil"
		if m := reInfoJobsLocation.FindStringSubmatch(card); m != nil {
			if l := cleanText(m[1]); l != "" {
				location = l
			}
		}

		// Entre os dados (salário, experiência, tipo) e o trecho da descrição
		meta, snippet := card, ""
		if i := strings.Index(card, "d-inline-flex flex-wrap"); i >= 0 {
			meta = card[i:]
			if j := strings.Index(meta, `<div class="text-medium">`); j >= 0 {
				snippet = meta[j:]
				meta = meta[:j]
				if k := strings.Index(snippet, "</div>"); k >= 0 {
					snippet = snippet[:k]
				}
			}
		}
		metaText := cleanText(meta)

		mod := domain.ModalityOnSite
		switch m := strings.ToLower(reInfoJobsMode.FindString(metaText)); {
		case m == "home office" || (m == "" && remoteSearch):
			mod = domain.ModalityRemote
		case m == "híbrido" || m == "hibrido" || m == "semipresencial":
			mod = domain.ModalityHybrid
		}

		desc := cleanText(snippet)
		if reInfoJobsPcD.MatchString(metaText) {
			desc += " (PcD)"
		}

		job := domain.Job{
			SourceID:    "infojobs",
			Title:       cleanText(titleM[1]),
			Company:     company,
			Location:    location,
			Modality:    mod,
			URL:         "https://www.infojobs.com.br" + hrefM[1],
			Description: truncateDesc(desc),
			PublishedAt: published,
			CollectedAt: now,
		}
		job.ID = job.GenerateID()
		jobs = append(jobs, job)
	}
	return jobs
}
