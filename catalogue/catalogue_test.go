// Tests du package catalogue : téléchargement paginé des stations (avec un faux
// serveur), association des sondes de température et recherche de rivières/poissons.
package catalogue

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"peche/api"
	"peche/modele"
)

// TestTelechargementEtRecherche simule 2 pages de stations (1 000 + 1), vérifie l'association
// de la sonde la plus proche et la recherche avec ou sans faute.
func TestTelechargementEtRecherche(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "hydrometrie"):
			// 2 pages : 1000 stations puis 1
			if r.URL.Query().Get("page") == "1" {
				var lignes []string
				for i := 0; i < 1000; i++ {
					lignes = append(lignes, fmt.Sprintf(`{"code_station":"Z%04d","libelle_station":"Le Ruisseau %d à Nulle-Part","libelle_cours_eau":"Ruisseau %d","libelle_commune":"NULLE-PART","code_departement":"99","libelle_departement":"TEST","longitude_station":1,"latitude_station":45}`, i, i, i))
				}
				fmt.Fprint(w, `{"count":1001,"next":"x","data":[`+strings.Join(lignes, ",")+`]}`)
				return
			}
			fmt.Fprint(w, `{"count":1001,"next":null,"data":[{"code_station":"O972001001","libelle_station":"La Garonne à Bordeaux","libelle_cours_eau":"La Garonne","libelle_commune":"BORDEAUX","code_departement":"33","libelle_departement":"GIRONDE","longitude_station":-0.5527,"latitude_station":44.8599}]}`)
		case strings.Contains(r.URL.Path, "temperature"):
			fmt.Fprint(w, `{"count":2,"next":null,"data":[
				{"code_station":"T1","libelle_station":"La Garonne à Bègles","libelle_cours_eau":"La Garonne","longitude":-0.54,"latitude":44.80},
				{"code_station":"T2","libelle_station":"La Garonne à Agen","libelle_cours_eau":"La Garonne","longitude":0.61,"latitude":44.20}]}`)
		}
	}))
	defer srv.Close()
	api.HubEauURL = srv.URL

	liste, err := Telecharger(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(liste) != 1001 {
		t.Fatalf("1001 stations attendues, obtenu %d", len(liste))
	}
	remplacer(liste, EtatRivieres{Complete: true})

	r, ok := RiviereParID("O972001001")
	if !ok || r.StationTemperature != "T1" || r.Lieu != "Bordeaux (33)" {
		t.Fatalf("station mal construite : %+v", r)
	}

	for _, q := range []string{"garonne", "garone", "garonne bordeaux", "bordeaux"} {
		s := ChercherRivieres(q, 5)
		if len(s) == 0 || s[0].ID != "O972001001" {
			t.Errorf("%q : la Garonne à Bordeaux devrait être en premier, obtenu %+v", q, s)
		}
	}
}

// TestRecherchePoissons vérifie la recherche de poissons : fautes, début de mot, autres noms.
func TestRecherchePoissons(t *testing.T) {
	ChargerPoissons([]modele.Poisson{
		{ID: "truite-fario", Nom: "Truite fario", AutresNoms: []string{"truite"}},
		{ID: "truite-de-mer", Nom: "Truite de mer", AutresNoms: []string{"truite"}},
		{ID: "chevesne", Nom: "Chevesne", AutresNoms: []string{"chevaine"}},
		{ID: "brochet", Nom: "Brochet"},
	})
	cas := map[string]string{"trute": "truite-fario", "brochet": "brochet", "brohcet": "brochet", "broch": "brochet", "chevaine": "chevesne", "truite": "truite-fario"}
	for q, attendu := range cas {
		s := ChercherPoissons(q, 3)
		if len(s) == 0 || s[0].ID != attendu {
			t.Errorf("%q : %s attendu, obtenu %+v", q, attendu, s)
		}
	}
}
