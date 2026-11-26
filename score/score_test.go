// Tests du calcul du score : conditions idéales, données manquantes,
// pression ignorée, notes de température aux limites.
package score

import (
	"testing"

	"peche/modele"
)

// Valeurs de la truite fario (Elliott 1981 ; Environment Agency 2008).
var truite = modele.Poisson{ID: "truite-fario", Nom: "Truite fario", TempOptMin: 4, TempOptMax: 19, TempMax: 25}

func dispo(v float64) modele.Mesure { return modele.Mesure{Disponible: true, Valeur: v} }

// TestConditionsIdeales eau à 12 °C, débit stable, vent faible : score de 100.
func TestConditionsIdeales(t *testing.T) {
	c := modele.Conditions{TempEau: dispo(12), VariationDebit: dispo(2), Vent: dispo(5)}
	r := Calculer(truite, c)
	if !r.Disponible || r.Score != 100 {
		t.Fatalf("score attendu 100, obtenu %d", r.Score)
	}
}

// TestLaPressionNeComptePas deux pressions opposées doivent donner le même score.
func TestLaPressionNeComptePas(t *testing.T) {
	a := Calculer(truite, modele.Conditions{TempEau: dispo(12), VariationDebit: dispo(0), Vent: dispo(5), VariationPression: dispo(-10)})
	b := Calculer(truite, modele.Conditions{TempEau: dispo(12), VariationDebit: dispo(0), Vent: dispo(5), VariationPression: dispo(+10)})
	if a.Score != b.Score {
		t.Fatal("la pression ne doit pas influencer le score")
	}
}

// TestDonneeManquanteRetireeDuCalcul sans température, le score est calculé sur les 2 autres critères.
func TestDonneeManquanteRetireeDuCalcul(t *testing.T) {
	c := modele.Conditions{
		TempEau:        modele.Indisponible("Hub'Eau", "sonde muette"),
		VariationDebit: dispo(0),
		Vent:           dispo(5),
	}
	r := Calculer(truite, c)
	if !r.Disponible || r.Score != 100 || r.NbCriteres != 2 {
		t.Fatalf("attendu 100 sur 2 critères, obtenu %d sur %d", r.Score, r.NbCriteres)
	}
	if r.Message == "" {
		t.Fatal("un message doit signaler l'absence de température")
	}
}

// TestPasAssezDeDonnees avec un seul critère disponible, aucun score n'est donné.
func TestPasAssezDeDonnees(t *testing.T) {
	c := modele.Conditions{
		TempEau:        modele.Indisponible("Hub'Eau", "x"),
		VariationDebit: modele.Indisponible("Hub'Eau", "x"),
		Vent:           dispo(5),
	}
	if r := Calculer(truite, c); r.Disponible {
		t.Fatal("avec un seul critère, aucun score ne doit être donné")
	}
}

// TestNoteTemperature vérifie la note de température aux points clés de la courbe.
func TestNoteTemperature(t *testing.T) {
	cas := []struct{ t, attendu float64 }{
		{0, 0}, {2, 50}, {4, 100}, {13, 100}, {19, 100}, {22, 50}, {25, 0}, {28, 0},
	}
	for _, c := range cas {
		if got := NoteTemperature(truite, c.t); got != c.attendu {
			t.Errorf("NoteTemperature(%v) = %v, attendu %v", c.t, got, c.attendu)
		}
	}
}

// TestEauTropChaude eau au-delà de la limite de la truite : note température 0, score 40.
func TestEauTropChaude(t *testing.T) {
	c := modele.Conditions{TempEau: dispo(26), VariationDebit: dispo(0), Vent: dispo(5)}
	r := Calculer(truite, c)
	if r.Score != 40 { // 0*60 + 100*25 + 100*15 = 4000 / 100
		t.Fatalf("score attendu 40, obtenu %d", r.Score)
	}
}
