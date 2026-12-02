package provider

import (
	"testing"
	"time"
	"vagas-go/internal/domain"
)

const geekPage = `<html><script type="application/ld+json">{"@type":"BreadcrumbList"}</script>
<script type="application/ld+json">{"@type":"JobPosting","title":"Desenvolvedor Java/Kotlin J&uacute;nior",
"datePosted":"2026-11-30","validThrough":"2027-02-28T20:35:33.562Z","description":"<p>Java e <b>Spring</b></p>",
"skills":"Java, Docker","jobLocationType":"TELECOMMUTE","hiringOrganization":{"name":"NTT DATA"}}</script></html>`

func TestGeekHunterPosting(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	gp, ok := findGeekHunterPosting(geekPage)
	if !ok {
		t.Fatal("JobPosting não encontrado")
	}
	job := gp.toJob("geekhunter", "https://www.geekhunter.com.br/ntt/jobs/x-1", now)
	if job.Title != "Desenvolvedor Java/Kotlin Júnior" || job.Company != "NTT DATA" ||
		job.Modality != domain.ModalityRemote || job.Stale || job.Description != "Skills: Java, Docker\nJava e Spring" {
		t.Errorf("campos inesperados: %+v", job)
	}

	// presencial sem cidade conhecida; vaga antiga fica marcada
	gp.JobLocationType = ""
	old := gp.toJob("geekhunter", "u", now.Add(100*24*time.Hour))
	if old.Location != geekHunterNoCityTag || old.Modality != domain.ModalityOnSite || !old.Stale {
		t.Errorf("presencial/antiga inesperada: %+v", old)
	}

	// cidade no título
	gp.Title = "Dev Júnior PRESENCIAL EM SÃO PAULO"
	if j := gp.toJob("geekhunter", "u", now); j.Location != "SÃO PAULO" {
		t.Errorf("cidade: %q", j.Location)
	}
	gp.Title = "Dev Júnior (Híbrido - Curitiba)"
	if j := gp.toJob("geekhunter", "u", now); j.Location != "Curitiba" || j.Modality != domain.ModalityHybrid {
		t.Errorf("híbrido: %+v", j)
	}
}

func TestGeekHunterSitemapFilter(t *testing.T) {
	for url, want := range map[string]bool{
		"/jobs/desenvolvedor-java-kotlin-junior-1": true,
		"/jobs/analista-trainee-ti-3":              true,
		"/jobs/desenvolvedor-java-senior-2":        false,
	} {
		if reGeekJunior.MatchString(url) != want {
			t.Errorf("%s: esperado %v", url, want)
		}
	}
}
