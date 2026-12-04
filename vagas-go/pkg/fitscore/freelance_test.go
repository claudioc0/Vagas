package fitscore_test

import (
	"testing"
	"vagas-go/internal/domain"
	"vagas-go/pkg/fitscore"
)

func TestEvaluateFreelance(t *testing.T) {
	cases := []struct {
		title  string
		skills []string
		ok     bool
	}{
		{"Claude Chatbot for Product Queries", []string{"Python", "AI Chatbot"}, true},
		{"Golang API for Inventory", nil, true},
		{"Senior Golang API", nil, false},
		{"Desenvolvimento de Agente de Ia para Whatsapp com N8n", nil, true},
		{"Python Machine Learning Pipeline, Jupyter Notebook & Analysis Report", nil, true},
		{"Fix 10 Small Bugs in Mobile App & Admin Panel", []string{"Node.js"}, true},
		{"Native Australian Voices for AI Training", []string{"AI"}, false},
		{"AI Futuristic Sci-Fi Short Film", []string{"AI"}, false},
		{"AI-Powered Travel Instagram Manager", []string{"AI"}, false},
		{"Convert PDF Tables to Excel", []string{"Python"}, false},
		{"Automated Cryptocurrency Trading Bot Development", []string{"Python"}, false},
		{"Java Spring Boot & React Developer (Residing in India only)", nil, false},
		{"Desktop Thermometer App Field Trial(only from Uk)", []string{"AI"}, false},
		{"Texas VIN Owner Data Lookup", []string{"SQL"}, false},
		{"Choose Ideal Claude.ai Plan", []string{"AI"}, false},
		{"Bpo financeiro", []string{"IA"}, false},
		{"TikTok Shop Growth & Automation Manager", []string{"automation"}, false},
		{"4BHK MEP & Wired Automation", []string{"automation"}, false},
		{"Data Entry with Python", []string{"Python"}, false},
		{"Python homework help", []string{"Python"}, false},
		{"Automatização de atendimento com Inteligência Artificial", nil, true},
		{"Redesign de telas para SaaS", []string{"React"}, false},
		{"Edição de vídeo com IA", nil, false},
		{"Experienced Developer for BGMI Emulator Hack", []string{"Python"}, false},
		{"Hindi 2D Family Series Animator", []string{"AI"}, false},
		{"India UPI and IMPS Payment Test", []string{"API", "Node.js"}, false},
		{"Fix my WordPress theme, ready to go", []string{"WordPress", "PHP"}, false},
	}
	for _, c := range cases {
		job := domain.Job{Title: c.title, Skills: c.skills, Seniority: domain.SeniorityFreelance, Modality: domain.ModalityRemote}
		score, reason, _ := fitscore.Evaluate(&job)
		if (score >= 50) != c.ok {
			t.Errorf("%q: score %d (%s), esperado aprovado=%v", c.title, score, reason, c.ok)
		}
	}
}

func TestEvaluateFreelanceRejectsINR(t *testing.T) {
	for budget, ok := range map[string]bool{
		"INR 12500–37500 (fixo) · 10 propostas": false,
		"USD 250–750 (fixo) · 10 propostas":     true,
	} {
		job := domain.Job{Title: "AI WhatsApp Order Automation", Location: budget, Seniority: domain.SeniorityFreelance, Modality: domain.ModalityRemote}
		if score, reason, _ := fitscore.Evaluate(&job); (score >= 50) != ok {
			t.Errorf("%q: score %d (%s), esperado aprovado=%v", budget, score, reason, ok)
		}
	}
}
