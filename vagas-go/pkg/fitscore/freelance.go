package fitscore

import (
	"regexp"
	"strings"
	"vagas-go/internal/domain"
)

// FreelanceReason prefixa o fit_reason de projetos freelance
const FreelanceReason = "Projeto freelance"

var (
	// Trabalhos fora de programação (ou antiéticos, como trabalhos acadêmicos) que as buscas trazem
	reFreelanceExclude = regexp.MustCompile(`(?i)\b(data\s+entry|logo|video\s+edit\w*|translat\w+|content\s+writ\w+|article\s+writ\w+|copywrit\w+|seo|marketing|telemarketing|virtual\s+assistant|lead\s+generation|cold\s+call\w*|sales|graphic\s+design|illustrat\w+|homework|assignment|thesis|dissertation|research|video\w*|animat\w+|music|track|audio|voice|speakers?|recording|annotat\w+|labell?ing|collect|collection|partner|hack\w*|cheat\w*|aimbot|betting|casino|gambling|payment\s+test\w*|v[ií]deos?|anima[cç][aã]o|design|redesign|ux|figma|reda[cç][aã]o|tradu[cç][aã]o|digita[cç][aã]o|tcc|trabalho\s+acad[eê]mico|faculdade|apostas?|cassino|vendas|tr[aá]fego)\b`)

	// Ruído visto nos alertas reais: trabalhos que citam IA ou dados mas não são desenvolvimento.
	// Cada grupo vira o motivo gravado no banco.
	freelanceRejections = []struct {
		Pattern *regexp.Regexp
		Reason  string
	}{
		{regexp.MustCompile(`(?i)(s[eê]nior\b|\bsenior\b|\bsr\.|\bpleno\b|\barchitect\b|\barquiteto\b|\belite\b|top\s+1%)`), "Projeto pede nível acima de Júnior"},
		{regexp.MustCompile(`(?i)(\bonly\s+from\b|\bresid\w+\b.*\bonly\b|\bus\s+remote\b)`), "Projeto restrito a outro país"},
		{regexp.MustCompile(`(?i)(\bfull[-\s]time\b|\bhead\s+of\b|/mo\b|\bopportunities\b)`), "Anúncio de emprego, não de projeto"},
		{regexp.MustCompile(`(?i)(\btrad(ing|er)\b|\bforex\b|\bcrypto\w*|op[cç][oõ]es\s+bin[aá]rias|pocket\s?option|polymarket|\badult\b|\broleplay\b|\breddit\b|reverse\s+engineering|profile\s+longevity|social\s+media\s+profiles|\bdisparos?\b|\binterview\b|\blookups?\b|\bvin\b|licensed\s+pi\b|tloxp)`), "Projeto de risco (apostas, trading, perfis ou dados de terceiros)"},
		{regexp.MustCompile(`(?i)(\bsocial\s+(media|posts?)\b|\bposting\b|\breels?\b|\bshorts\b|\byoutube\b|\bcarousel\b|\bblogs?\b|\barticles?\b|\bfilm\b|\bdrama\b|\bteaser\b|\bdocumentary\b|\bpromo\b|\bad\b|\bphotos?\b|\bvoices?\b|\blivestream\b|\binstagram\s+(page|manager|growth)\b|\bgrowth\b.{0,20}\b(manager|strategy)\b|\bbusiness\s+expansion\b)`), "Conteúdo ou redes sociais"},
		{regexp.MustCompile(`(?i)(\bai\s+training\b|\btraining\s+work\b|\breviewers?\b|\btesters?\b|\bcontributor\b|\btutor\w*|\bmentor\w*|\bconsult(ant|ation)\b|\brecruit\w*|\brespondents\b|\bappointment\s+setter\b|\bmanuscript\b|\bjournal\b|\bvaluation\b|\bfeasibility\b)`), "Consultoria, aula, pesquisa ou treino de IA"},
		{regexp.MustCompile(`(?i)(\b(to|into)\s+excel\b|\bcopy\b|\bdata\s+(cleaning|compilation)\b|cadastro\s+de\s+dados|\bspreadsheet\b|\bleads\s+needed\b|\bphone\s+list\b|\bbusiness\s+emails\b|\bcontact\s+details\b|\baccounting\b|\breconciliation\b|\bledger\b|\btally\b|\bbpo\b|\bplc\b|\bscada\b|\bmep\b|\bwired\b)`), "Digitação, planilhas, contatos ou área não relacionada"},
		{regexp.MustCompile(`(?i)(^\W*(buy|acquire|rent)\b|\bsubscriptions?\b|\bclaude\.ai\s+plan\b)`), "Compra ou aluguel, não é projeto"},
	}

	// O título precisa indicar algo a construir ou programar; citar IA não basta
	reFreelanceBuild = regexp.MustCompile(`(?i)\b(apps?|aplicativos?|aplica[cç]([aã]o|[oõ]es)|aplicaci[oó]n|sistemas?|systems?|plataformas?|platforms?|web|websites?|sites?|saas|apis?|bots?|chat\s*bots?|rob[oô]s?|agents?|agentes?|automa(tion|te|ted|[cç][aã]o|tiza[cç][aã]o|tizaci[oó]n|tizar)|integra\p{L}*|scripts?|scrap\p{L}*|dashboard|pipeline|crm|erp|back[\s-]*end|front[\s-]*end|full[\s-]*stack|developers?|development|desenvolv\p{L}*|desarroll\p{L}*|programador\p{L}*|programmer|software|python|golang|react|node(\.?js)?|typescript|laravel|flutter|llm|rag|machine\s+learning|workflow|atendente\s+virtual|assistente|bugs?|n8n|chatgpt|openai)($|[^\p{L}])`)

	// "go" isolado é palavra comum em inglês, por isso só "golang"
	freelanceAreas = []struct {
		Pattern *regexp.Regexp
		Points  int
		Tag     string
	}{
		{regexp.MustCompile(`(?i)\b(ai|llms?|gpt|chatgpt|openai|anthropic|claude|gemini|genai|rag|langchain|machine\s+learning|artificial\s+intelligence|intelig[eê]ncia\s+artificial|ia)\b`), 15, "IA/LLM"},
		{regexp.MustCompile(`(?i)\b(chat\s*bots?|ai\s+agents?|agentic|agentes?\s+de\s+ia)\b`), 10, "Chatbot/Agentes"},
		{regexp.MustCompile(`(?i)\b(automation|automa[cç][aã]o|automatiza[cç][aã]o|n8n|web\s*scraping|scraper|raspagem)\b`), 10, "Automação"},
		{regexp.MustCompile(`(?i)\bpython\b`), 15, "Python"},
		{regexp.MustCompile(`(?i)\bgolang\b`), 15, "Go"},
		{regexp.MustCompile(`(?i)\b(react(\.?js)?|next\.?js)\b`), 10, "React"},
		{regexp.MustCompile(`(?i)\b(node(\.?js)?|typescript)\b`), 10, "Node/TS"},
		{regexp.MustCompile(`(?i)\b(data\s+(analysis|analytics|engineering|science)|sql|power\s*bi|etl|an[aá]lise\s+de\s+dados|engenharia\s+de\s+dados)\b`), 10, "Dados"},
	}
)

// evaluateFreelance pontua projetos: não há nível Júnior, importam a área e a concorrência.
// A área é buscada no título e nas skills; a descrição gera ruído demais.
func evaluateFreelance(job *domain.Job) (int, string, []string) {
	// O orçamento vem no início de Location (ex.: "INR 12500–37500 (fixo) · 10 propostas")
	if strings.HasPrefix(job.Location, "INR ") {
		return 0, "Projeto com orçamento em rúpias indianas (INR)", nil
	}
	if reFreelanceExclude.MatchString(job.Title) {
		return 0, "Projeto fora da área de programação", nil
	}
	for _, r := range freelanceRejections {
		if r.Pattern.MatchString(job.Title) {
			return 0, r.Reason, nil
		}
	}
	if !reFreelanceBuild.MatchString(job.Title) {
		return 0, "Título não indica projeto de programação", nil
	}

	text := job.Title + " | " + strings.Join(job.Skills, " | ")
	score := 45
	var tags []string
	for _, area := range freelanceAreas {
		if area.Pattern.MatchString(text) {
			score += area.Points
			tags = append(tags, area.Tag)
		}
	}
	if len(tags) == 0 {
		return 0, "Projeto sem relação com as áreas de interesse", nil
	}

	// Bônus por baixa concorrência
	switch {
	case job.Bids <= 10:
		score += 10
	case job.Bids <= 20:
		score += 5
	}
	if score > 100 {
		score = 100
	}
	return score, FreelanceReason + " (" + strings.Join(tags, ", ") + ")", tags
}
