// Tests de la recherche tolérante aux fautes (normalisation, Levenshtein, score).
package recherche

import "testing"

// TestNormaliser minuscules, accents, ponctuation et articles.
func TestNormaliser(t *testing.T) {
	if got := Normaliser("L'Isle à Abzac"); got != "l isle a abzac" {
		t.Fatalf("obtenu %q", got)
	}
	if got := Mots("La Grande-Leyre"); len(got) != 2 || got[0] != "grande" || got[1] != "leyre" {
		t.Fatalf("obtenu %v", got)
	}
}

// TestLevenshtein une lettre manquante = distance 1.
func TestLevenshtein(t *testing.T) {
	if d := Levenshtein("garone", "garonne"); d != 1 {
		t.Fatalf("attendu 1, obtenu %d", d)
	}
}

// TestScore textes qui doivent (ou non) correspondre à « La Garonne à Langon ».
func TestScore(t *testing.T) {
	garonne := Mots("La Garonne à Langon")
	cas := []struct {
		tape  string
		match bool
	}{
		{"garonne", true},
		{"garo", true},           // début de mot
		{"garone", true},         // faute de frappe
		{"Garonne langon", true}, // plusieurs mots
		{"la garonne", true},     // article ignoré
		{"dordogne", false},      // autre rivière
		{"garonne bordeaux", false},
	}
	for _, c := range cas {
		s := Score(Mots(c.tape), garonne, Mots("Garonne"))
		if (s > 0) != c.match {
			t.Errorf("%q : score %.1f, correspondance attendue = %v", c.tape, s, c.match)
		}
	}
}

// TestTruiteAvantTruiteDeMer les deux truites doivent correspondre à « truite ».
func TestTruiteAvantTruiteDeMer(t *testing.T) {
	a := Score(Mots("truite"), Mots("Truite fario"), Mots("Truite fario"))
	b := Score(Mots("truite"), Mots("Truite de mer"), Mots("Truite de mer"))
	if a <= 0 || b <= 0 {
		t.Fatal("les deux doivent correspondre")
	}
}
