package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"vagas-go/internal/domain"
)

// ProgramaThor: listagem renderizada no servidor (o robots.txt só bloqueia áreas de
// login). O site inteiro tem poucas dezenas de vagas; o cartão traz nível, local,
// contrato e tecnologias, e não há data de publicação (vale a data da primeira coleta).
const (
	programaThorBase     = "https://programathor.com.br"
	programaThorMaxPages = 3
)

var (
	reThorCard    = regexp.MustCompile(`<div class="cell-list ">`)
	reThorHref    = regexp.MustCompile(`href="(/jobs/\d+[^"]*)"`)
	reThorTitle   = regexp.MustCompile(`(?s)<h3[^>]*>(.*?)</h3>`)
	reThorField   = regexp.MustCompile(`(?s)<i class='[^']*fa-(briefcase|map-marker-alt|chart-bar|file-alt)[^']*'></i>(.*?)</span>`)
	reThorTag     = regexp.MustCompile(`tag-list background-gray'>([^<]*)<`)
	reThorMode    = regexp.MustCompile(`(?i)\((presencial|h[ií]brido|remoto)\)`)
	reThorSenior  = regexp.MustCompile(`(?i)(pleno|s[eê]nior|especialista|lead)`)
	reThorHasPage = regexp.MustCompile(`expertise-tag`)
)

type ProgramaThorProvider struct {
	freelanceSource
	client *http.Client
	paths  []string
}

func NewProgramaThorProvider() *ProgramaThorProvider {
	return &ProgramaThorProvider{
		client: &http.Client{Timeout: 15 * time.Second},
		paths:  []string{"/jobs?expertise=J%C3%BAnior", "/jobs-city/curitiba"},
	}
}

func (p *ProgramaThorProvider) ID() string   { return "programathor" }
func (p *ProgramaThorProvider) Name() string { return "ProgramaThor (Vagas)" }

func (p *ProgramaThorProvider) Fetch(ctx context.Context) ([]domain.Job, error) {
	var (
		all  []domain.Job
		errs []error
		seen = make(map[string]bool)
		now  = time.Now()
	)
	for _, path := range p.paths {
		for page := 1; page <= programaThorMaxPages; page++ {
			u := programaThorBase + path
			if page > 1 {
				sep := "?"
				if strings.Contains(path, "?") {
					sep = "&"
				}
				u += fmt.Sprintf("%spage=%d", sep, page)
			}
			body, err := fetchHTML(ctx, p.client, u)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s página %d: %w", path, page, err))
				break
			}
			if !reThorHasPage.MatchString(body) {
				errs = append(errs, fmt.Errorf("%s página %d: layout não reconhecido", path, page))
				break
			}
			jobs, cards := parseProgramaThor(body, now)
			for _, j := range jobs {
				if !seen[j.URL] {
					seen[j.URL] = true
					all = append(all, j)
				}
			}
			if cards == 0 {
				break
			}
		}
	}
	return all, errors.Join(errs...)
}

// parseProgramaThor devolve as vagas de nível júnior/trainee e o total de cartões lidos.
func parseProgramaThor(body string, now time.Time) ([]domain.Job, int) {
	var jobs []domain.Job
	cards := 0
	for _, card := range reThorCard.Split(body, -1)[1:] {
		hrefM := reThorHref.FindStringSubmatch(card)
		if hrefM == nil {
			continue
		}
		cards++

		fields := map[string]string{}
		for _, m := range reThorField.FindAllStringSubmatch(card, -1) {
			fields[m[1]] = cleanText(m[2])
		}
		level := fields["chart-bar"]
		// A página mostra o nível; só entram júnior/trainee/estágio (o scorer decide o resto)
		if level == "" || reThorSenior.MatchString(level) {
			continue
		}

		title := ""
		if m := reThorTitle.FindStringSubmatch(card); m != nil {
			title = cleanText(m[1])
		}
		if title == "" {
			slug := strings.TrimPrefix(hrefM[1], "/jobs/")
			slug = strings.TrimLeft(slug, "0123456789-")
			title = strings.Title(strings.ReplaceAll(slug, "-", " ")) //nolint:staticcheck
		}

		location, mod := "Brasil", domain.ModalityOnSite
		rawLoc := fields["map-marker-alt"]
		if strings.EqualFold(rawLoc, "Remoto") {
			mod = domain.ModalityRemote
		} else if rawLoc != "" {
			location = strings.TrimSpace(strings.SplitN(rawLoc, "(", 2)[0])
			switch strings.ToLower(strings.Trim(reThorMode.FindString(rawLoc), "()")) {
			case "híbrido", "hibrido":
				mod = domain.ModalityHybrid
			case "remoto":
				mod = domain.ModalityRemote
			}
		}

		var tags []string
		for _, m := range reThorTag.FindAllStringSubmatch(card, -1) {
			tags = append(tags, cleanText(m[1]))
		}
		// O nível entra na descrição para o scorer reconhecer "júnior" mesmo fora do título
		desc := fmt.Sprintf("Nível: %s. Contrato: %s. Tecnologias: %s", level, fields["file-alt"], strings.Join(tags, ", "))

		company := fields["briefcase"]
		if company == "" {
			company = "Confidencial / ProgramaThor"
		}
		job := domain.Job{
			SourceID:    "programathor",
			Title:       title,
			Company:     company,
			Location:    location,
			Modality:    mod,
			Seniority:   level,
			URL:         programaThorBase + hrefM[1],
			Description: desc,
			PublishedAt: now,
			CollectedAt: now,
		}
		job.ID = job.GenerateID()
		jobs = append(jobs, job)
	}
	return jobs, cards
}
