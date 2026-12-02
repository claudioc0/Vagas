package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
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
<span class="job-search-card__location">Brasil</span>
<time class="job-search-card__listdate" datetime="2026-12-02">h&aacute; 1 hora</time>
</div></li><li>
<div class="base-card" data-entity-urn="urn:li:jobPosting:111">
<h3 class="base-search-card__title">Dev J&uacute;nior (Remoto)</h3>
<h4 class="base-search-card__subtitle"><a href="x">Beta</a></h4>
<span class="job-search-card__location">Curitiba, PR</span>
<time datetime="2026-12-02">h&aacute; 2 horas</time>
</div></li></ul>`

type memState map[string]string

func (m memState) GetState(_ context.Context, k string) (string, error) { return m[k], nil }
func (m memState) SetState(_ context.Context, k, v string) error        { m[k] = v; return nil }

func TestParseLinkedInCards(t *testing.T) {
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	remote := parseLinkedInCards(linkedinCards, true, now)
	if len(remote) != 2 {
		t.Fatalf("esperava 2 vagas, obteve %d", len(remote))
	}
	j := remote[0]
	if j.Title != "Desenvolvedor Python Júnior" || j.Company != "Acme" || j.URL != "https://www.linkedin.com/jobs/view/4496648039" ||
		j.Modality != domain.ModalityRemote {
		t.Errorf("campos inesperados: %+v", j)
	}

	// Busca não remota: só o texto do título indica remoto
	local := parseLinkedInCards(linkedinCards, false, now)
	if local[0].Modality != domain.ModalityOnSite || local[1].Modality != domain.ModalityRemote {
		t.Errorf("modalidades inesperadas: %v / %v", local[0].Modality, local[1].Modality)
	}
}

func TestLinkedInLimitedWarnsOnce(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	state := memState{}
	p := NewLinkedInProvider(state)
	p.baseURL, p.pause = srv.URL, time.Millisecond

	// 1ª execução limitada: avisa e para na primeira resposta 429
	if _, err := p.Fetch(context.Background()); err == nil {
		t.Fatal("primeira execução limitada deveria avisar")
	}
	if calls != 1 || state[linkedinBlockedState] == "" {
		t.Fatalf("esperava 1 chamada e estado gravado; chamadas=%d estado=%q", calls, state[linkedinBlockedState])
	}
	// 2ª execução ainda limitada: sem novo aviso, só uma sonda
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatalf("segunda execução não deveria avisar de novo: %v", err)
	}
	if calls != 2 {
		t.Errorf("esperava 1 sonda (2 chamadas no total), obteve %d", calls)
	}
}

func TestLinkedInRecovers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(linkedinCards))
	}))
	defer srv.Close()

	state := memState{linkedinBlockedState: "2026-12-02T10:00:00Z"}
	p := NewLinkedInProvider(state)
	p.baseURL, p.pause = srv.URL, time.Millisecond

	jobs, err := p.Fetch(context.Background())
	if err != nil || len(jobs) != 2 {
		t.Fatalf("esperava 2 vagas sem erro; obteve %d, %v", len(jobs), err)
	}
	if state[linkedinBlockedState] != "" {
		t.Error("o estado de bloqueio deveria ser limpo")
	}
}

func TestLinkedInBatchRotation(t *testing.T) {
	p := NewLinkedInProvider(nil)
	seen := map[string]bool{}
	for slot := 0; slot < 4; slot++ {
		p.now = func() time.Time { return time.Unix(int64(slot)*900, 0) }
		batch := p.currentBatch()
		if len(batch) != linkedinPerRun {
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
