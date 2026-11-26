// Ce fichier récupère la MÉTÉO depuis Open-Meteo : vent, rafales,
// pression atmosphérique et évolution de la pression sur 24 h.
// Documentation de l'API : https://open-meteo.com/en/docs
package api

import (
	"context"
	"fmt"
	"math"
	"time"

	"peche/modele"
)

// Nom de la source affiché sur la page.
const sourceMeteo = "Open-Meteo"

// reponseOpenMeteo reprend la structure de la réponse JSON d'Open-Meteo
// (seulement les champs utiles). Les heures sont en UTC (fuseau par défaut de l'API).
//
// Exemple simplifié de réponse :
//
//	{"current": {"time": "2026-11-26T09:15", "wind_speed_10m": 11.4, ...},
//	 "hourly":  {"time": ["2026-11-24T00:00", ...], "pressure_msl": [1015.2, ...]}}
type reponseOpenMeteo struct {
	// Valeurs actuelles.
	Current struct {
		Time        string   `json:"time"`
		WindSpeed   *float64 `json:"wind_speed_10m"` // vent moyen à 10 m du sol (km/h)
		WindGusts   *float64 `json:"wind_gusts_10m"` // rafales (km/h)
		PressureMSL *float64 `json:"pressure_msl"`   // pression ramenée au niveau de la mer (hPa)
	} `json:"current"`
	// Valeurs heure par heure (passé et prévisions), pour calculer la variation sur 24 h.
	Hourly struct {
		Time        []string   `json:"time"`
		PressureMSL []*float64 `json:"pressure_msl"`
	} `json:"hourly"`
}

// Les pointeurs (*float64) permettent de distinguer "valeur absente (null)"
// de "valeur égale à 0" : une valeur absente donne un pointeur nil.

// RecupererMeteo remplit le vent, les rafales, la pression et sa variation sur 24 h.
// En cas d'erreur, ces mesures sont marquées indisponibles avec la raison.
func RecupererMeteo(ctx context.Context, r modele.Riviere, c *modele.Conditions) {
	// Construction de l'URL :
	//   - current      : valeurs actuelles demandées ;
	//   - hourly       : série horaire de pression ;
	//   - past_days=2  : inclut les 2 jours passés (pour comparer avec il y a 24 h) ;
	//   - forecast_days=1 : inutile de demander plus de prévisions.
	url := fmt.Sprintf(
		"%s/v1/forecast?latitude=%.4f&longitude=%.4f"+
			"&current=wind_speed_10m,wind_gusts_10m,pressure_msl"+
			"&hourly=pressure_msl&past_days=2&forecast_days=1&wind_speed_unit=kmh",
		OpenMeteoURL, r.Latitude, r.Longitude)

	var rep reponseOpenMeteo
	if err := getJSON(ctx, url, &rep); err != nil {
		// L'API ne répond pas : toutes les données météo sont indisponibles.
		raison := "Open-Meteo : " + err.Error()
		c.Vent = modele.Indisponible(sourceMeteo, raison)
		c.Rafales = modele.Indisponible(sourceMeteo, raison)
		c.Pression = modele.Indisponible(sourceMeteo, raison)
		c.VariationPression = modele.Indisponible(sourceMeteo, raison)
		return
	}

	// Date des valeurs actuelles (format "2026-11-26T09:15", en UTC).
	date, err := time.Parse("2006-01-02T15:04", rep.Current.Time)
	if err != nil {
		date = time.Time{} // date inconnue : elle ne sera simplement pas affichée
	}

	c.Vent = mesureMeteo(rep.Current.WindSpeed, "km/h", date)
	c.Rafales = mesureMeteo(rep.Current.WindGusts, "km/h", date)
	c.Pression = mesureMeteo(rep.Current.PressureMSL, "hPa", date)
	c.VariationPression = variationPression(rep, date)
}

// mesureMeteo transforme une valeur de l'API en Mesure (indisponible si absente).
func mesureMeteo(v *float64, unite string, date time.Time) modele.Mesure {
	if v == nil {
		return modele.Indisponible(sourceMeteo, "valeur absente de la réponse")
	}
	return modele.Mesure{Disponible: true, Valeur: *v, Unite: unite, Date: date, Source: sourceMeteo}
}

// variationPression compare la pression de l'heure actuelle à celle d'il y a 24 h.
// Résultat en hPa : positif = la pression monte, négatif = elle baisse.
func variationPression(rep reponseOpenMeteo, maintenant time.Time) modele.Mesure {
	if maintenant.IsZero() {
		return modele.Indisponible(sourceMeteo, "heure de la mesure inconnue")
	}
	// Les valeurs horaires sont à l'heure pile : 09:15 -> 09:00.
	heure := maintenant.Truncate(time.Hour)
	actuelle := valeurHoraire(rep, heure)
	passee := valeurHoraire(rep, heure.Add(-24*time.Hour))
	if actuelle == nil || passee == nil {
		return modele.Indisponible(sourceMeteo, "historique de pression incomplet")
	}
	// Arrondi à 0,1 hPa.
	delta := math.Round((*actuelle-*passee)*10) / 10
	return modele.Mesure{Disponible: true, Valeur: delta, Unite: "hPa/24 h", Date: maintenant, Source: sourceMeteo}
}

// valeurHoraire cherche la pression d'une heure donnée dans la série horaire.
// Renvoie nil si l'heure n'est pas dans la série ou si la valeur est absente.
func valeurHoraire(rep reponseOpenMeteo, heure time.Time) *float64 {
	cible := heure.UTC().Format("2006-01-02T15:04") // même format que l'API
	for i, t := range rep.Hourly.Time {
		if t == cible && i < len(rep.Hourly.PressureMSL) {
			return rep.Hourly.PressureMSL[i]
		}
	}
	return nil
}
