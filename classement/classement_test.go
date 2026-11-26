package classement

import (
	"testing"

	"peche/modele"
)

// mesure crée une mesure disponible (raccourci pour les tests).
func mesure(v float64) modele.Mesure { return modele.Mesure{Disponible: true, Valeur: v} }

// station crée une station avec une température d'eau, un vent et un débit stable.
func station(id, riviere string, tempEau, vent float64) Station {
	return Station{
		Riviere: modele.Riviere{ID: id, Nom: riviere},
		Conditions: modele.Conditions{
			TempEau:        mesure(tempEau),
			VariationDebit: mesure(0),
			Vent:           mesure(vent),
		},
		TempEstimee: true,
	}
}

func TestEstimerTempEau(t *testing.T) {
	cas := map[float64]float64{
		0:   5,    // 5 + 0,75 × 0
		10:  12.5, // 5 + 7,5
		20:  20,   // 5 + 15
		-10: 0,    // jamais sous 0 °C
	}
	for air, attendu := range cas {
		if got := EstimerTempEau(air); got != attendu {
			t.Errorf("EstimerTempEau(%v) = %v, attendu %v", air, got, attendu)
		}
	}
}

func TestEnMetropole(t *testing.T) {
	if !EnMetropole(44.84, -0.58) { // Bordeaux
		t.Error("Bordeaux devrait être en métropole")
	}
	if !EnMetropole(41.93, 8.74) { // Ajaccio
		t.Error("Ajaccio devrait être en métropole")
	}
	if EnMetropole(16.2, -61.6) { // Guadeloupe
		t.Error("la Guadeloupe ne devrait pas être en métropole")
	}
}

func TestClasser(t *testing.T) {
	poissons := []modele.Poisson{
		{ID: "truite", Nom: "Truite", Famille: "Salmonidés", TempOptMin: 7, TempOptMax: 17, TempMax: 25},
		{ID: "carpe", Nom: "Carpe", Famille: "Cyprinidés", TempOptMin: 20, TempOptMax: 28, TempMax: 35},
	}
	stations := []Station{
		station("A", "La Froide", 12, 5),    // idéal truite
		station("B", "La Froide", 12, 5),    // même rivière : doit être ignorée
		station("C", "La Tiède", 16, 5),     // truite OK mais loin du milieu de l'optimum (12 °C)
		station("D", "La Chaude", 24, 5),    // idéal carpe, trop chaud pour la truite
		station("E", "La Venteuse", 12, 45), // vent fort : score plus bas
	}
	familles := Classer(poissons, stations)
	if len(familles) != 2 || familles[0].Nom != "Salmonidés" || familles[1].Nom != "Cyprinidés" {
		t.Fatalf("familles inattendues : %+v", familles)
	}

	// Salmonidés : A (12 °C, au milieu de l'optimum) avant C, B écartée (même rivière),
	// la venteuse et la chaude derrière.
	sal := familles[0].Entrees
	ordre := ""
	for _, e := range sal {
		ordre += e.Riviere.ID
	}
	if ordre != "ACED" {
		t.Errorf("ordre Salmonidés = %s, attendu ACED", ordre)
	}
	if sal[0].Rang != 1 || sal[0].Score != 100 || sal[0].Poisson.ID != "truite" {
		t.Errorf("premier Salmonidés inattendu : %+v", sal[0])
	}

	// Cyprinidés : la rivière chaude en tête.
	if familles[1].Entrees[0].Riviere.ID != "D" {
		t.Errorf("premier Cyprinidés = %s, attendu D", familles[1].Entrees[0].Riviere.ID)
	}
}

func TestCache(t *testing.T) {
	chemin := t.TempDir() + "/classement.json"
	e := Etat{Pret: true, NbStation: 3, Familles: []Famille{{Nom: "Salmonidés", Entrees: []Entree{{Rang: 1, Score: 90}}}}}
	if err := ecrireCache(chemin, e); err != nil {
		t.Fatal(err)
	}
	lu, err := lireCache(chemin)
	if err != nil || lu.NbStation != 3 || lu.Familles[0].Entrees[0].Score != 90 {
		t.Errorf("cache relu incorrect : %+v (%v)", lu, err)
	}
	if _, err := lireCache(t.TempDir() + "/absent.json"); err == nil {
		t.Error("un fichier absent devrait donner une erreur")
	}
}
