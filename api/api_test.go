// Tests du package api.
// Les vraies API ne sont pas appelées : httptest crée un faux serveur local qui
// renvoie des réponses au même format qu'Open-Meteo et Hub'Eau.
// Lancer les tests : go test ./...
package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"peche/modele"
)

// Faux serveur qui renvoie des réponses au même format que les vraies API.
func fauxServeur(t *testing.T, maintenant time.Time) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/forecast"):
			fmt.Fprint(w, reponseMeteoTest(maintenant))
		case strings.HasPrefix(r.URL.Path, "/api/v2/hydrometrie/observations_tr"):
			w.WriteHeader(http.StatusPartialContent) // comme Hub'Eau quand il y a d'autres pages
			fmt.Fprint(w, reponseDebitTest(maintenant))
		case strings.HasPrefix(r.URL.Path, "/api/v1/temperature/chronique"):
			// Dernière mesure en juin : trop ancienne
			fmt.Fprint(w, `{"count":1,"data":[{"date_mesure_temp":"2026-06-18","heure_mesure_temp":"15:00:00","resultat":19.294}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func reponseMeteoTest(m time.Time) string {
	heure := m.UTC().Truncate(time.Hour)
	var temps, pressions []string
	for h := -48; h <= 12; h++ {
		t := heure.Add(time.Duration(h) * time.Hour)
		temps = append(temps, `"`+t.Format("2006-01-02T15:04")+`"`)
		p := 1015.0
		if h == -24 {
			p = 1019.0
		}
		pressions = append(pressions, fmt.Sprintf("%.1f", p))
	}
	return fmt.Sprintf(`{"current":{"time":"%s","wind_speed_10m":12.3,"wind_gusts_10m":25.1,"pressure_msl":1015.0},
		"hourly":{"time":[%s],"pressure_msl":[%s]}}`,
		m.UTC().Format("2006-01-02T15:04"), strings.Join(temps, ","), strings.Join(pressions, ","))
}

func reponseDebitTest(m time.Time) string {
	var obs []string
	for h := 0; h <= 30; h++ {
		t := m.Add(-time.Duration(h) * time.Hour).UTC().Format(time.RFC3339)
		v := 2000.0
		if h >= 24 {
			v = 1600.0
		}
		obs = append(obs, fmt.Sprintf(`{"date_obs":"%s","resultat_obs":%.1f}`, t, v))
	}
	return `{"count":31,"data":[` + strings.Join(obs, ",") + `]}`
}

// TestRecuperationComplete vérifie qu'une récupération normale remplit toutes les mesures,
// et qu'une température de juin est bien jugée trop ancienne.
func TestRecuperationComplete(t *testing.T) {
	ViderCache()
	m := time.Date(2026, 11, 26, 9, 15, 0, 0, time.UTC)
	Maintenant = func() time.Time { return m }
	srv := fauxServeur(t, m)
	defer srv.Close()
	OpenMeteoURL, HubEauURL = srv.URL, srv.URL

	r := modele.Riviere{Latitude: 44.6, Longitude: -0.03, StationDebit: "X", StationTemperature: "Y"}
	var c modele.Conditions
	ctx := context.Background()
	RecupererMeteo(ctx, r, &c)
	RecupererDebit(ctx, r, &c)
	RecupererTemperature(ctx, r, &c)

	if !c.Vent.Disponible || c.Vent.Valeur != 12.3 {
		t.Errorf("vent : %+v", c.Vent)
	}
	if !c.VariationPression.Disponible || c.VariationPression.Valeur != -4 {
		t.Errorf("variation pression : %+v", c.VariationPression)
	}
	if !c.Debit.Disponible || c.Debit.Valeur != 2 {
		t.Errorf("débit (m³/s) : %+v", c.Debit)
	}
	if !c.VariationDebit.Disponible || c.VariationDebit.Valeur != 25 {
		t.Errorf("variation débit : %+v", c.VariationDebit)
	}
	if c.TempEau.Disponible {
		t.Errorf("une température de juin doit être indisponible : %+v", c.TempEau)
	}
}

// TestApiEnPanne vérifie qu'une API en panne (erreur 500) donne des mesures
// indisponibles avec une raison, sans faire planter le site.
func TestApiEnPanne(t *testing.T) {
	ViderCache()
	Attentes = []time.Duration{time.Millisecond, time.Millisecond}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "erreur", http.StatusInternalServerError)
	}))
	defer srv.Close()
	OpenMeteoURL, HubEauURL = srv.URL, srv.URL

	var c modele.Conditions
	r := modele.Riviere{StationDebit: "X", StationTemperature: "Y"}
	RecupererMeteo(context.Background(), r, &c)
	RecupererDebit(context.Background(), r, &c)
	if c.Vent.Disponible || c.Debit.Disponible || c.Vent.Raison == "" {
		t.Fatal("une API en panne doit donner des mesures indisponibles avec une raison")
	}
}

// TestNouvelleTentativeApres502 simule deux erreurs 502 puis une réussite : la 3e tentative
// doit réussir, et un 2e appel identique doit venir du cache.
func TestNouvelleTentativeApres502(t *testing.T) {
	ViderCache()
	Attentes = []time.Duration{time.Millisecond, time.Millisecond}
	appels := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appels++
		if appels < 3 {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, `{"current":{"time":"2026-11-26T09:15","wind_speed_10m":8,"wind_gusts_10m":15,"pressure_msl":1010},"hourly":{"time":[],"pressure_msl":[]}}`)
	}))
	defer srv.Close()
	OpenMeteoURL = srv.URL

	var c modele.Conditions
	RecupererMeteo(context.Background(), modele.Riviere{}, &c)
	if !c.Vent.Disponible || appels != 3 {
		t.Fatalf("après deux 502, la 3e tentative doit réussir (appels=%d, vent=%+v)", appels, c.Vent)
	}

	// Deuxième appel identique : servi par le cache, sans nouvel appel.
	RecupererMeteo(context.Background(), modele.Riviere{}, &c)
	if appels != 3 {
		t.Fatalf("la réponse aurait dû venir du cache (appels=%d)", appels)
	}
}

// TestRepliSurLaHauteur vérifie que, sans débit publié, la hauteur d'eau est utilisée.
func TestRepliSurLaHauteur(t *testing.T) {
	ViderCache()
	m := time.Date(2026, 11, 26, 9, 15, 0, 0, time.UTC)
	Maintenant = func() time.Time { return m }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("grandeur_hydro") == "Q" {
			fmt.Fprint(w, `{"count":0,"data":[]}`)
			return
		}
		fmt.Fprintf(w, `{"data":[{"date_obs":"%s","resultat_obs":1450},{"date_obs":"%s","resultat_obs":1200}]}`,
			m.Format(time.RFC3339), m.Add(-24*time.Hour).Format(time.RFC3339))
	}))
	defer srv.Close()
	HubEauURL = srv.URL

	var c modele.Conditions
	RecupererDebit(context.Background(), modele.Riviere{StationDebit: "X"}, &c)
	if c.Debit.Disponible {
		t.Fatal("le débit doit être indisponible")
	}
	if !c.VariationHauteur.Disponible || c.VariationHauteur.Valeur != 25 {
		t.Fatalf("variation de hauteur attendue +25 cm : %+v", c.VariationHauteur)
	}
}
