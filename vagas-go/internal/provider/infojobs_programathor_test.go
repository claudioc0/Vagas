package provider

import (
	"testing"
	"time"
	"vagas-go/internal/domain"
)

const infoJobsFixture = `<div class="js_vacanciesGridFragment mb-16">
<div class="card js_rowCard active"><div id="vacancy1" data-id="1" class="js_vacancyLoad js_cardLink" data-href="/vaga-de-analista-desenvolvedor-junior-em-sao-paulo__12240739.aspx">
<div hidden class="js_date" data-value="2026/11/23 11:09:00"><div class="tag"><span> NOVA </span></div></div>
<a class="text-decoration-none" href="/vaga-de-x__1.aspx"><h2 class="h3 js_vacancyTitle"> Analista Desenvolvedor J&#xFA;nior </h2></a>
<div class="d-flex align-items-baseline"><div class="text-body"><a class="text-body" href="https://www.infojobs.com.br/empresa-x__5.aspx"> REPONTO GENTE E <span class="text-nowrap"> GEST&#xC3;O <span onclick="event.stopPropagation();" data-bs-title="<div class='t'>Este selo <a href='x'>Saiba</a></div>" title="<div>selo</div>"><svg class="icon"><use xlink:href="#verified" /></svg></span></span></a></div></div>
</div>
<div class="mb-8"> Curitiba - PR<span hidden class="js_divUserVagaDistance">, <span>0</span> Km de voc&#xEA;.</span></div>
<div class="d-inline-flex flex-wrap mb-8 text-medium" style="gap: 2px 16px"><div><svg class="icon"><use/></svg> A combinar </div><div> Entre 1 e 3 anos </div><div> Ensino Superior </div><div> PcD </div><div> Presencial </div></div>
<div class="text-medium"> Desenvolvimento em Python e SQL. Home office eventual. </div>
</div>
<div class="card js_rowCard"><div data-href="/vaga-de-dev-antiga__2.aspx"><div hidden class="js_date" data-value="2026/09/01 10:00:00"></div><h2 class="js_vacancyTitle">Dev Antiga</h2></div></div>
</div>`

func TestParseInfoJobs(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	jobs := parseInfoJobs(infoJobsFixture, false, now)
	if len(jobs) != 1 {
		t.Fatalf("esperava 1 vaga (a antiga é descartada), obteve %d", len(jobs))
	}
	j := jobs[0]
	if j.Title != "Analista Desenvolvedor Júnior" || j.Company != "REPONTO GENTE E GESTÃO" || j.Location != "Curitiba - PR" ||
		j.Modality != domain.ModalityOnSite || j.URL != "https://www.infojobs.com.br/vaga-de-analista-desenvolvedor-junior-em-sao-paulo__12240739.aspx" {
		t.Errorf("campos inesperados: %+v", j)
	}
	if j.Description != "Desenvolvimento em Python e SQL. Home office eventual. (PcD)" {
		t.Errorf("descrição inesperada: %q", j.Description)
	}
	if !j.PublishedAt.Equal(time.Date(2026, 11, 23, 14, 9, 0, 0, time.UTC)) {
		t.Errorf("data inesperada: %v", j.PublishedAt)
	}
	// busca home office, sem rótulo de tipo no cartão: assume remoto
	noMode := parseInfoJobs(infoJobsFixture, true, now)
	if noMode[0].Modality != domain.ModalityOnSite {
		t.Errorf("rótulo Presencial do cartão deveria prevalecer, obteve %v", noMode[0].Modality)
	}
}

const thorFixture = `<div class="expertise-tag">Júnior</div>
<div class="cell-list "> <a href="/jobs/33935-desenvolvedor-a-python-junior"> <div class="cell-list-content"><h3 class="text-24">Desenvolvedor(a) Python Júnior</h3><div class='cell-list-content-icon'><span><i class='fa fa-briefcase'></i>Strategi Capital</span><span><i class='fas fa-map-marker-alt'></i>Curitiba  (Presencial)</span><span><i class='far fa-chart-bar'></i>Júnior</span><span><i class='far fa-file-alt'></i>PJ</span></div><div><span class='tag-list background-gray'>Python</span><span class='tag-list background-gray'>API</span></div></div></a></div>
<div class="cell-list "> <a href="/jobs/33724-flutter-senior"> <div class="cell-list-content"><h3>Flutter Sênior</h3><div class='cell-list-content-icon'><span><i class='fa fa-briefcase'></i>Ubuntu</span><span><i class='fas fa-map-marker-alt'></i>Remoto</span><span><i class='far fa-chart-bar'></i>Sênior</span></div></div></a></div>
<div class="cell-list "> <a href="/jobs/33925-dev-sustentacao"> <div class="cell-list-content"><div class='cell-list-content-icon'><span><i class='fa fa-briefcase'></i>Velvet</span><span><i class='fas fa-map-marker-alt'></i>Remoto</span><span><i class='far fa-chart-bar'></i>Júnior</span><span><i class='far fa-file-alt'></i>CLT / PJ</span></div></div></a></div>`

func TestParseProgramaThor(t *testing.T) {
	jobs, cards := parseProgramaThor(thorFixture, time.Now())
	if cards != 3 || len(jobs) != 2 {
		t.Fatalf("esperava 3 cartões e 2 vagas, obteve %d e %d", cards, len(jobs))
	}
	a := jobs[0]
	if a.Title != "Desenvolvedor(a) Python Júnior" || a.Company != "Strategi Capital" || a.Location != "Curitiba" ||
		a.Modality != domain.ModalityOnSite || a.URL != "https://programathor.com.br/jobs/33935-desenvolvedor-a-python-junior" ||
		a.Description != "Nível: Júnior. Contrato: PJ. Tecnologias: Python, API" {
		t.Errorf("campos inesperados: %+v", a)
	}
	b := jobs[1]
	if b.Modality != domain.ModalityRemote || b.Title != "Dev Sustentacao" {
		t.Errorf("remota/sem título inesperada: %+v", b)
	}
}
