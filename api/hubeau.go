// Ce fichier récupère les données de la RIVIÈRE depuis Hub'Eau :
//   - débit (ou, à défaut, hauteur d'eau) et son évolution sur 24 h ;
//   - température de l'eau, si une sonde existe.
//
// Documentation : https://hubeau.eaufrance.fr/page/api-hydrometrie
// et https://hubeau.eaufrance.fr/page/api-temperature-continu
package api

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"peche/modele"
)

// Nom de la source affiché sur la page.
const sourceHubEau = "Hub'Eau"

// Au-delà de ces durées, une mesure est jugée trop ancienne pour être utilisée.
// Une valeur de juin ne dit rien de la rivière aujourd'hui : on préfère
// l'afficher comme indisponible plutôt que de fausser le score.
const (
	AgeMaxNiveau      = 12 * time.Hour // débit / hauteur : mesurés toutes les 5 à 60 min normalement
	AgeMaxTemperature = 72 * time.Hour // température : sondes moins fréquentes
)

// Fuseau horaire français, pour afficher les dates à l'heure locale.
var paris = chargerFuseau()

// chargerFuseau charge le fuseau "Europe/Paris" (ou UTC en cas de problème).
func chargerFuseau() *time.Location {
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		return time.UTC
	}
	return loc
}

// ---------- Débit et hauteur (API Hydrométrie v2) ----------

// reponseHydro reprend la réponse de /observations_tr (seulement les champs demandés).
// Exemple : {"data": [{"date_obs": "2026-11-26T08:15:00Z", "resultat_obs": 1840.0}, ...]}
type reponseHydro struct {
	Data []struct {
		DateObs     string   `json:"date_obs"`
		ResultatObs *float64 `json:"resultat_obs"` // débit en l/s ou hauteur en mm
	} `json:"data"`
}

// observation est une mesure lue et convertie (date Go + valeur).
type observation struct {
	date   time.Time
	valeur float64
}

// RecupererDebit remplit le débit et sa variation sur 24 h.
// Si la station ne publie pas de débit, on se rabat sur la hauteur d'eau :
// elle permet aussi de détecter une crue.
func RecupererDebit(ctx context.Context, r modele.Riviere, c *modele.Conditions) {
	// Message utilisé pour les cartes "hauteur" quand le débit suffit.
	pasDeHauteur := modele.Indisponible(sourceHubEau, "non utilisée (le débit est disponible)")

	// Aucune station associée : tout est indisponible.
	if r.StationDebit == "" {
		raison := "aucune station de mesure pour cette rivière"
		c.Debit = modele.Indisponible(sourceHubEau, raison)
		c.VariationDebit = modele.Indisponible(sourceHubEau, raison)
		c.Hauteur = modele.Indisponible(sourceHubEau, raison)
		c.VariationHauteur = modele.Indisponible(sourceHubEau, raison)
		return
	}

	// 1. On essaie le débit (grandeur "Q").
	obsQ, errQ := observationsHydro(ctx, r.StationDebit, "Q")
	if errQ == "" {
		derniere := plusRecente(obsQ)
		c.Debit = modele.Mesure{
			Disponible: true,
			Valeur:     derniere.valeur / 1000, // l'API donne des l/s ; on affiche des m³/s
			Unite:      "m³/s",
			Date:       derniere.date,
			Source:     sourceHubEau,
		}
		c.VariationDebit = variation(obsQ, derniere, true)
		c.Hauteur, c.VariationHauteur = pasDeHauteur, pasDeHauteur
		return
	}
	// Pas de débit : on garde la raison pour l'afficher.
	c.Debit = modele.Indisponible(sourceHubEau, errQ)
	c.VariationDebit = modele.Indisponible(sourceHubEau, errQ)

	// 2. Repli : hauteur d'eau (grandeur "H", en mm dans l'API).
	obsH, errH := observationsHydro(ctx, r.StationDebit, "H")
	if errH != "" {
		c.Hauteur = modele.Indisponible(sourceHubEau, errH)
		c.VariationHauteur = modele.Indisponible(sourceHubEau, errH)
		return
	}
	derniere := plusRecente(obsH)
	c.Hauteur = modele.Mesure{Disponible: true, Valeur: derniere.valeur / 1000, Unite: "m", Date: derniere.date, Source: sourceHubEau}
	c.VariationHauteur = variation(obsH, derniere, false)
}

// observationsHydro renvoie les observations des 26 dernières heures pour une grandeur
// ("Q" = débit, "H" = hauteur), ou un message expliquant pourquoi il n'y en a pas.
// Le message vide ("") signifie : pas d'erreur.
func observationsHydro(ctx context.Context, station, grandeur string) ([]observation, string) {
	// On ne demande que les 26 dernières heures (24 h + marge) : réponse plus légère,
	// donc moins de risque d'erreur 502 côté Hub'Eau.
	debut := Maintenant().Add(-26 * time.Hour).UTC().Format("2006-01-02T15:04:05Z")
	url := fmt.Sprintf("%s/api/v2/hydrometrie/observations_tr?code_entite=%s&grandeur_hydro=%s&date_debut_obs=%s&size=1000&fields=date_obs,resultat_obs",
		HubEauURL, station, grandeur, debut)

	var rep reponseHydro
	if err := getJSON(ctx, url, &rep); err != nil {
		return nil, "Hub'Eau : " + err.Error()
	}

	// Conversion des données brutes : on ignore les valeurs absentes ou les dates illisibles.
	var obs []observation
	for _, d := range rep.Data {
		if d.ResultatObs == nil {
			continue
		}
		t, err := time.Parse(time.RFC3339, d.DateObs) // format "2026-11-26T08:15:00Z"
		if err != nil {
			continue
		}
		obs = append(obs, observation{date: t, valeur: *d.ResultatObs})
	}

	// Nom lisible de la grandeur pour les messages.
	nom := map[string]string{"Q": "débit", "H": "hauteur d'eau"}[grandeur]
	if len(obs) == 0 {
		return nil, "la station ne publie pas de " + nom + " en ce moment"
	}
	if d := plusRecente(obs); Maintenant().Sub(d.date) > AgeMaxNiveau {
		return nil, "dernière mesure de " + nom + " trop ancienne (" + formatDate(d.date) + ")"
	}
	return obs, ""
}

// plusRecente renvoie l'observation la plus récente.
// On ne suppose pas que l'API trie les résultats : on cherche nous-mêmes.
func plusRecente(obs []observation) observation {
	d := obs[0]
	for _, o := range obs {
		if o.date.After(d.date) {
			d = o
		}
	}
	return d
}

// variation compare la dernière mesure à celle la plus proche de 24 h avant.
// enPourcent = true : variation en % (débit). Sinon : différence en cm (hauteur en mm).
func variation(obs []observation, derniere observation, enPourcent bool) modele.Mesure {
	// On cherche la mesure la plus proche de "dernière - 24 h".
	cible := derniere.date.Add(-24 * time.Hour)
	var ref *observation
	ecartMin := 3 * time.Hour // on tolère 3 h d'écart au maximum
	for i := range obs {
		ecart := obs[i].date.Sub(cible)
		if ecart < 0 {
			ecart = -ecart // valeur absolue
		}
		if ecart <= ecartMin {
			ecartMin = ecart
			ref = &obs[i]
		}
	}
	if ref == nil {
		return modele.Indisponible(sourceHubEau, "pas de mesure d'il y a 24 h pour comparer")
	}

	// Hauteur : différence en cm (l'API donne des mm, d'où la division par 10).
	if !enPourcent {
		cm := math.Round((derniere.valeur-ref.valeur)/10*10) / 10 // arrondi à 0,1 cm
		return modele.Mesure{Disponible: true, Valeur: cm, Unite: "cm/24 h", Date: derniere.date, Source: sourceHubEau}
	}

	// Débit : variation en %. Impossible de diviser par un débit nul.
	if ref.valeur <= 0 {
		return modele.Indisponible(sourceHubEau, "débit de référence nul, variation incalculable")
	}
	pct := math.Round((derniere.valeur-ref.valeur)/ref.valeur*100*10) / 10 // arrondi à 0,1 %
	return modele.Mesure{Disponible: true, Valeur: pct, Unite: "%/24 h", Date: derniere.date, Source: sourceHubEau}
}

// ---------- Température de l'eau (API Température v1) ----------

// reponseTemp reprend la réponse de /temperature/chronique.
// La date et l'heure sont dans deux champs séparés.
type reponseTemp struct {
	Data []struct {
		DateMesure  string   `json:"date_mesure_temp"`  // "2026-06-18"
		HeureMesure string   `json:"heure_mesure_temp"` // "15:00:00"
		Resultat    *float64 `json:"resultat"`          // °C
	} `json:"data"`
}

// RecupererTemperature remplit la température de l'eau si elle est disponible et récente.
func RecupererTemperature(ctx context.Context, r modele.Riviere, c *modele.Conditions) {
	if r.StationTemperature == "" {
		c.TempEau = modele.Indisponible(sourceHubEau, "aucune sonde de température proche sur ce cours d'eau")
		return
	}

	// sort=desc : les mesures les plus récentes d'abord ; size=5 suffit.
	url := fmt.Sprintf("%s/api/v1/temperature/chronique?code_station=%s&sort=desc&size=5",
		HubEauURL, r.StationTemperature)

	var rep reponseTemp
	if err := getJSON(ctx, url, &rep); err != nil {
		c.TempEau = modele.Indisponible(sourceHubEau, "Hub'Eau : "+err.Error())
		return
	}

	// On cherche la mesure la plus récente parmi celles reçues.
	var meilleure *modele.Mesure
	for _, d := range rep.Data {
		if d.Resultat == nil {
			continue
		}
		heure := strings.TrimSpace(d.HeureMesure)
		if heure == "" {
			heure = "00:00:00"
		}
		// Date + heure assemblées, interprétées à l'heure française.
		t, err := time.ParseInLocation("2006-01-02 15:04:05", d.DateMesure+" "+heure, paris)
		if err != nil {
			continue
		}
		if meilleure == nil || t.After(meilleure.Date) {
			meilleure = &modele.Mesure{
				Disponible: true,
				Valeur:     math.Round(*d.Resultat*10) / 10, // arrondi à 0,1 °C
				Unite:      "°C",
				Date:       t,
				Source:     sourceHubEau,
			}
		}
	}

	if meilleure == nil {
		c.TempEau = modele.Indisponible(sourceHubEau, "la sonde n'a publié aucune mesure")
		return
	}

	// Mesure trop ancienne : on l'affiche dans la raison (avec sa date), mais on ne l'utilise pas.
	if Maintenant().Sub(meilleure.Date) > AgeMaxTemperature {
		c.TempEau = modele.Indisponible(sourceHubEau,
			"dernière mesure trop ancienne ("+formatDate(meilleure.Date)+", "+
				strings.Replace(strconv.FormatFloat(meilleure.Valeur, 'f', 1, 64), ".", ",", 1)+" °C)")
		return
	}
	c.TempEau = *meilleure
}

// formatDate affiche une date à la française : "18/06/2026 à 15h00".
// En Go, le format s'écrit avec une date de référence : le 2 janvier 2006 à 15h04.
func formatDate(t time.Time) string {
	return t.In(paris).Format("02/01/2006 à 15h04")
}
