package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"vagas-go/internal/domain"
)

const linkedinCards = `<ul><li>
<div class="base-card" data-entity-urn="urn:li:jobPosting:4496648039">
<a class="base-card__full-link" href="https://br.linkedin.com/jobs/view/dev-junior-at-acme-4496648039?position=1"></a>
<h3 class="base-search-card__title">Desenvolvedor Python J&uacute;nior</h3>
<h4 class="base-search-card__subtitle"><a href="x">Acme</a></h4>
<span class="job-search-card__location">S&atilde;o Paulo, SP</span>
<time class="job-search-card__listdate" datetime="2026-12-02">h&aacute; 1 hora</time>
</div></li><li>
<div class="base-card" data-entity-urn="urn:li:jobPosting:4490000111">
<h3 class="base-search-card__title">Dev J&uacute;nior (Remoto)</h3>
<h4 class="base-search-card__subtitle"><a href="x">Beta</a></h4>
<span class="job-search-card__location">Curitiba, PR</span>
<time datetime="2026-12-02">h&aacute; 2 horas</time>
</div></li><li>
<div class="base-card" data-entity-urn="urn:li:jobPosting:4490000222">
<h3 class="base-search-card__title">Contador S&ecirc;nior</h3>
<h4 class="base-search-card__subtitle"><a href="x">Gama</a></h4>
<span class="job-search-card__location">Brasil</span>
<time datetime="2026-12-02">h&aacute; 3 horas</time>
</div></li></ul>`

func linkedinDetail(text string) string {
	return `<div class="show-more-less-html__markup show-more-less-html__markup--clamp-after-5"><p>` + text + `</p></div>`
}

type memState map[string]string

func (m memState) GetState(_ context.Context, k string) (string, error) { return m[k], nil }
func (m memState) SetState(_ context.Context, k, v string) error        { m[k] = v; return nil }

func TestParseLinkedInCards(t *testing.T) {
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	jobs := parseLinkedInCards(linkedinCards, now)
	if len(jobs) != 3 {
		t.Fatalf("esperava 3 vagas, obteve %d", len(jobs))
	}
	a := jobs[0]
	if a.Title != "Desenvolvedor Python Júnior" || a.Company != "Acme" || a.URL != "https://www.linkedin.com/jobs/view/4496648039" {
		t.Errorf("campos inesperados: %+v", a)
	}
	// o cartão não informa modalidade: cidade sem pista vira presencial; "Remoto" no título vale; só país fica indefinida
	if a.Modality != domain.ModalityOnSite || jobs[1].Modality != domain.ModalityRemote || jobs[2].Modality != domain.ModalityUnknown {
		t.Errorf("modalidades inesperadas: %v / %v / %v", a.Modality, jobs[1].Modality, jobs[2].Modality)
	}
}

func TestClassifyLinkedInModality(t *testing.T) {
	cases := []struct {
		name, title, loc, desc string
		want                   domain.Modality
	}{
		{"remoto no título", "Dev Júnior (Remote)", "São Paulo, SP", "", domain.ModalityRemote},
		{"híbrido no título", "Dev Júnior - Híbrido", "São Paulo, SP", "100% remoto", domain.ModalityHybrid},
		{"descrição presencial", "Dev Júnior", "São Paulo, SP", "Posição presencial em São Paulo. Responsabilidades...", domain.ModalityOnSite},
		{"descrição híbrida vence remoto", "Dev Júnior", "Brasil", "Modelo híbrido, com 2 dias de home office", domain.ModalityHybrid},
		{"dias no escritório", "Dev Júnior", "Brasil", "3 dias por semana no escritório", domain.ModalityHybrid},
		{"descrição remota", "Dev Júnior", "Brasil", "Vaga 100% remota para todo o Brasil", domain.ModalityRemote},
		{"presencial negado vira remoto", "Dev Júnior", "Brasil", "Trabalho remoto, não é presencial", domain.ModalityRemote},
		{"sem pista com cidade", "Dev Júnior", "Itajubá, MG", "Atuar com Python", domain.ModalityOnSite},
		{"sem pista só país", "Dev Júnior", "Brasil", "Atuar com Python", domain.ModalityUnknown},
	}
	for _, c := range cases {
		if got := classifyLinkedInModality(c.title, c.loc, c.desc); got != c.want {
			t.Errorf("%s: obteve %v, esperava %v", c.name, got, c.want)
		}
	}
}

// linkedinServer simula a busca e a página de detalhe
func linkedinServer(detail map[string]string, searchStatus int, searches, details *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/detail/") {
			atomic.AddInt32(details, 1)
			id := strings.TrimPrefix(r.URL.Path, "/detail/")
			if d, ok := detail[id]; ok {
				_, _ = w.Write([]byte(d))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		atomic.AddInt32(searches, 1)
		if searchStatus != http.StatusOK {
			w.WriteHeader(searchStatus)
			return
		}
		_, _ = w.Write([]byte(linkedinCards))
	}))
}

func newTestLinkedIn(srv *httptest.Server, state StateStore, known map[string]bool) *LinkedInProvider {
	p := NewLinkedInProvider(state, known)
	p.baseURL, p.detailURL, p.pause = srv.URL, srv.URL+"/detail/", time.Millisecond
	return p
}

func TestLinkedInUsesDescriptionForModality(t *testing.T) {
	var searches, details int32
	srv := linkedinServer(map[string]string{
		"4496648039": linkedinDetail("Posição presencial em São Paulo."),
		"4490000111": linkedinDetail("Vaga 100% remota."),
	}, http.StatusOK, &searches, &details)
	defer srv.Close()

	jobs, err := newTestLinkedIn(srv, memState{}, nil).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("esperava 3 vagas (a do contador segue sem detalhe), obteve %d", len(jobs))
	}
	byID := map[string]domain.Job{}
	for _, j := range jobs {
		byID[j.URL[strings.LastIndex(j.URL, "/")+1:]] = j
	}
	if byID["4496648039"].Modality != domain.ModalityOnSite || !strings.Contains(byID["4496648039"].Description, "presencial") {
		t.Errorf("a vaga presencial deveria ser lida pela descrição: %+v", byID["4496648039"])
	}
	// título "(Remoto)" já define remoto no cartão; mesmo assim a descrição é guardada
	if byID["4490000111"].Modality != domain.ModalityRemote {
		t.Errorf("modalidade inesperada: %v", byID["4490000111"].Modality)
	}
	// só abre a página das vagas que passam no filtro de título (a do contador sênior não passa)
	if details != 2 {
		t.Errorf("esperava 2 páginas de detalhe, obteve %d", details)
	}
}

func TestLinkedInDropsRepostedJob(t *testing.T) {
	// mesma vaga republicada com outro número: mesma empresa, título e local
	repost := strings.Replace(linkedinCards, "urn:li:jobPosting:4490000222", "urn:li:jobPosting:4490000333", 1)
	repost = strings.Replace(repost, "Contador S&ecirc;nior", "Dev J&uacute;nior (Remoto)", 1)
	repost = strings.Replace(repost, "Gama", "Beta", 1)
	repost = strings.Replace(repost, "<span class=\"job-search-card__location\">Brasil", "<span class=\"job-search-card__location\">Curitiba, PR", 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/detail/") {
			_, _ = w.Write([]byte(linkedinDetail("Remoto.")))
			return
		}
		_, _ = w.Write([]byte(repost))
	}))
	defer srv.Close()

	jobs, err := newTestLinkedIn(srv, memState{}, nil).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, j := range jobs {
		if j.Company == "Beta" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("a vaga republicada deveria aparecer uma vez, apareceu %d", count)
	}
}

func TestLinkedInSkipsKnownAndRetriesFailedDetail(t *testing.T) {
	var searches, details int32
	// a vaga 111 não tem página de detalhe (404): não deve ser devolvida, para tentar de novo depois
	srv := linkedinServer(map[string]string{"4496648039": linkedinDetail("Híbrido.")}, http.StatusOK, &searches, &details)
	defer srv.Close()

	known := map[string]bool{"https://www.linkedin.com/jobs/view/4490000222": true}
	jobs, err := newTestLinkedIn(srv, memState{}, known).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || !strings.HasSuffix(jobs[0].URL, "4496648039") || jobs[0].Modality != domain.ModalityHybrid {
		t.Fatalf("resultado inesperado: %+v", jobs)
	}
}

func TestLinkedInLimitedWarnsOnce(t *testing.T) {
	var searches, details int32
	srv := linkedinServer(nil, http.StatusTooManyRequests, &searches, &details)
	defer srv.Close()

	state := memState{}
	p := newTestLinkedIn(srv, state, nil)

	// 1ª execução limitada: avisa e para na primeira resposta 429
	if _, err := p.Fetch(context.Background()); err == nil {
		t.Fatal("primeira execução limitada deveria avisar")
	}
	if searches != 1 || state[linkedinBlockedState] == "" {
		t.Fatalf("esperava 1 chamada e estado gravado; chamadas=%d estado=%q", searches, state[linkedinBlockedState])
	}
	// 2ª execução ainda limitada: sem novo aviso, só uma sonda
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatalf("segunda execução não deveria avisar de novo: %v", err)
	}
	if searches != 2 {
		t.Errorf("esperava 1 sonda (2 chamadas no total), obteve %d", searches)
	}
}

func TestLinkedInRecovers(t *testing.T) {
	var searches, details int32
	srv := linkedinServer(map[string]string{
		"4496648039": linkedinDetail("Remoto."), "4490000111": linkedinDetail("Remoto."),
	}, http.StatusOK, &searches, &details)
	defer srv.Close()

	state := memState{linkedinBlockedState: "2026-12-02T10:00:00Z"}
	jobs, err := newTestLinkedIn(srv, state, nil).Fetch(context.Background())
	if err != nil || len(jobs) != 3 {
		t.Fatalf("esperava 3 vagas sem erro; obteve %d, %v", len(jobs), err)
	}
	if state[linkedinBlockedState] != "" {
		t.Error("o estado de bloqueio deveria ser limpo")
	}
}

func TestLinkedInBatchRotation(t *testing.T) {
	p := NewLinkedInProvider(nil, nil)
	seen := map[string]bool{}
	cycles := (len(p.queries) + linkedinPerRun - 1) / linkedinPerRun
	for slot := 0; slot < cycles; slot++ {
		p.now = func() time.Time { return time.Unix(int64(slot)*900, 0) }
		batch := p.currentBatch()
		if len(batch) == 0 || len(batch) > linkedinPerRun {
			t.Fatalf("lote %d com %d consultas", slot, len(batch))
		}
		for _, q := range batch {
			seen[q.keywords+"|"+q.location] = true
		}
	}
	if len(seen) != len(p.queries) {
		t.Errorf("o rodízio cobriu %d de %d consultas", len(seen), len(p.queries))
	}
}

func TestLinkedInDedupKeyMatchesRemotar(t *testing.T) {
	a := domain.Job{URL: "https://www.linkedin.com/jobs/view/4490170698"}
	b := domain.Job{URL: "https://www.linkedin.com/jobs/view/4490170698/?utm_source=remotar"}
	c := domain.Job{URL: "https://br.linkedin.com/jobs/view/analista-junior-at-acme-4490170698?position=1"}
	if a.DedupKey() != b.DedupKey() || a.DedupKey() != c.DedupKey() {
		t.Errorf("chaves diferentes: %q %q %q", a.DedupKey(), b.DedupKey(), c.DedupKey())
	}
}
