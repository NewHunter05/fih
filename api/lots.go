// Ce fichier récupère les données de BEAUCOUP de stations à la fois,
// pour le classement de la page d'accueil (package classement).
//
// Interroger les ~4 000 stations une par une demanderait des milliers de
// requêtes. Hub'Eau et Open-Meteo acceptent plusieurs stations (ou plusieurs
// points GPS) dans une même requête : on les regroupe par "lots".
package api

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"peche/modele"
)

// Taille des lots : assez grande pour limiter le nombre de requêtes,
// assez petite pour que chaque réponse reste raisonnable.
const (
	TailleLotHubEau    = 100 // stations par requête de débit / hauteur
	TailleLotSondes    = 100 // sondes par requête de température
	TailleLotOpenMeteo = 100 // points GPS par requête météo
)

// getJSONLot : comme getJSONSansCache, mais avec le client patient des lots.
func getJSONLot(ctx context.Context, url string, dest any) error {
	return getJSONOptions(ctx, clientLots, url, dest, false)
}

// requetesSimultanees limite le nombre de requêtes envoyées en même temps,
// pour ne pas surcharger les API publiques.
const requetesSimultanees = 3

// enLots découpe une liste en morceaux de taille n.
// Exemple : enLots([a b c d e], 2) -> [[a b] [c d] [e]]
func enLots(liste []string, n int) [][]string {
	var lots [][]string
	for len(liste) > n {
		lots = append(lots, liste[:n])
		liste = liste[n:]
	}
	if len(liste) > 0 {
		lots = append(lots, liste)
	}
	return lots
}

// pourChaqueLot appelle f sur chaque lot, avec au plus requetesSimultanees appels en même temps.
// Le "canal" sem sert de jeton : il faut en prendre un pour lancer un appel.
func pourChaqueLot(lots [][]string, f func(lot []string)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, requetesSimultanees)
	for _, lot := range lots {
		wg.Add(1)
		sem <- struct{}{} // prend un jeton (attend s'il n'y en a plus)
		go func() {
			defer wg.Done()
			defer func() { <-sem }() // rend le jeton
			f(lot)
		}()
	}
	wg.Wait()
}

// ---------- Débit / hauteur de plusieurs stations ----------

// reponseHydroLot est comme reponseHydro, avec en plus le code de la station
// (indispensable pour savoir à quelle station appartient chaque mesure).
type reponseHydroLot struct {
	Data []struct {
		CodeStation string   `json:"code_station"`
		DateObs     string   `json:"date_obs"`
		ResultatObs *float64 `json:"resultat_obs"`
	} `json:"data"`
	Next *string `json:"next"` // page suivante éventuelle
}

// RecupererHydroEnLot remplit, pour chaque station de la map (clé = code station),
// la variation du débit sur 24 h ou, à défaut, la variation de la hauteur d'eau.
// Les stations sans données récentes restent "indisponibles".
func RecupererHydroEnLot(ctx context.Context, conds map[string]*modele.Conditions) {
	codes := make([]string, 0, len(conds))
	for code, c := range conds {
		raison := "pas de mesure récente"
		c.VariationDebit = modele.Indisponible(sourceHubEau, raison)
		c.VariationHauteur = modele.Indisponible(sourceHubEau, raison)
		codes = append(codes, code)
	}

	// 1. Débit ("Q") pour toutes les stations.
	obsQ := observationsEnLot(ctx, codes, "Q")
	var sansDebit []string
	for _, code := range codes {
		obs := obsQ[code]
		if len(obs) == 0 || Maintenant().Sub(plusRecente(obs).date) > AgeMaxNiveau {
			sansDebit = append(sansDebit, code)
			continue
		}
		conds[code].VariationDebit = variation(obs, plusRecente(obs), true)
	}

	// 2. Hauteur ("H") seulement pour celles qui ne publient pas de débit.
	obsH := observationsEnLot(ctx, sansDebit, "H")
	for _, code := range sansDebit {
		obs := obsH[code]
		if len(obs) == 0 || Maintenant().Sub(plusRecente(obs).date) > AgeMaxNiveau {
			continue
		}
		conds[code].VariationHauteur = variation(obs, plusRecente(obs), false)
	}
}

// observationsEnLot renvoie, rangées par station, les observations utiles au calcul
// de la variation sur 24 h. Pour alléger les réponses (et donc les rendre beaucoup
// plus rapides), on ne demande pas les 26 dernières heures entières mais deux
// petites fenêtres :
//   - les 4 dernières heures (la dernière mesure, publiée avec jusqu'à 1 à 2 h de retard) ;
//   - de 29 h à 23 h avant maintenant (la mesure d'il y a 24 h, à ±3 h près, voir variation).
func observationsEnLot(ctx context.Context, codes []string, grandeur string) map[string][]observation {
	res := map[string][]observation{}
	var mu sync.Mutex // plusieurs lots remplissent "res" en même temps
	format := func(d time.Duration) string { return Maintenant().Add(-d).UTC().Format("2006-01-02T15:04:05Z") }
	fenetres := []string{
		"&date_debut_obs=" + format(4*time.Hour),
		"&date_debut_obs=" + format(29*time.Hour) + "&date_fin_obs=" + format(23*time.Hour),
	}

	pourChaqueLot(enLots(codes, TailleLotHubEau), func(lot []string) {
		for _, fenetre := range fenetres {
			url := fmt.Sprintf("%s/api/v2/hydrometrie/observations_tr?code_entite=%s&grandeur_hydro=%s%s&size=20000&fields=code_station,date_obs,resultat_obs",
				HubEauURL, strings.Join(lot, ","), grandeur, fenetre)
			// On suit les pages suivantes (10 au maximum, par sécurité).
			for page := 0; page < 10 && url != ""; page++ {
				var rep reponseHydroLot
				if err := getJSONLot(ctx, url, &rep); err != nil {
					break // fenêtre ignorée : les stations concernées resteront indisponibles
				}
				mu.Lock()
				for _, d := range rep.Data {
					if d.ResultatObs == nil {
						continue
					}
					if t, err := time.Parse(time.RFC3339, d.DateObs); err == nil {
						res[d.CodeStation] = append(res[d.CodeStation], observation{date: t, valeur: *d.ResultatObs})
					}
				}
				mu.Unlock()
				url = ""
				if rep.Next != nil {
					url = *rep.Next
				}
			}
		}
	})
	return res
}

// ---------- Température de l'eau de plusieurs sondes ----------

// reponseTempLot : comme reponseTemp, avec le code de la sonde.
type reponseTempLot struct {
	Data []struct {
		CodeStation string   `json:"code_station"`
		DateMesure  string   `json:"date_mesure_temp"`
		HeureMesure string   `json:"heure_mesure_temp"`
		Resultat    *float64 `json:"resultat"`
	} `json:"data"`
}

// TemperaturesEnLot renvoie la dernière température MESURÉE de chaque sonde,
// seulement si elle a moins de AgeMaxTemperature. Les sondes sans mesure
// récente sont absentes de la map.
func TemperaturesEnLot(ctx context.Context, sondes []string) map[string]modele.Mesure {
	res := map[string]modele.Mesure{}
	var mu sync.Mutex
	debut := Maintenant().Add(-AgeMaxTemperature).In(paris).Format("2006-01-02")

	pourChaqueLot(enLots(sondes, TailleLotSondes), func(lot []string) {
		url := fmt.Sprintf("%s/api/v1/temperature/chronique?code_station=%s&date_debut_mesure=%s&size=20000&fields=code_station,date_mesure_temp,heure_mesure_temp,resultat",
			HubEauURL, strings.Join(lot, ","), debut)
		var rep reponseTempLot
		if err := getJSONLot(ctx, url, &rep); err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, d := range rep.Data {
			if d.Resultat == nil {
				continue
			}
			heure := strings.TrimSpace(d.HeureMesure)
			if heure == "" {
				heure = "00:00:00"
			}
			t, err := time.ParseInLocation("2006-01-02 15:04:05", d.DateMesure+" "+heure, paris)
			if err != nil || Maintenant().Sub(t) > AgeMaxTemperature {
				continue
			}
			// On garde la mesure la plus récente de chaque sonde.
			if m, ok := res[d.CodeStation]; !ok || t.After(m.Date) {
				res[d.CodeStation] = modele.Mesure{Disponible: true, Valeur: math.Round(*d.Resultat*10) / 10,
					Unite: "°C", Date: t, Source: sourceHubEau}
			}
		}
	})
	return res
}

// ---------- Météo de plusieurs points ----------

// Point est une position GPS.
type Point struct{ Lat, Lon float64 }

// MeteoPoint est la météo utile au classement pour un point.
type MeteoPoint struct {
	Vent       modele.Mesure // vent actuel (km/h)
	AirMoyen7j modele.Mesure // température moyenne de l'air sur les 7 derniers jours (°C)
}

// reponseMeteoPoint est la réponse d'Open-Meteo pour UN point.
// Quand on demande plusieurs points, Open-Meteo renvoie une liste de ces réponses, dans le même ordre.
type reponseMeteoPoint struct {
	Current struct {
		Time      string   `json:"time"`
		WindSpeed *float64 `json:"wind_speed_10m"`
	} `json:"current"`
	Daily struct {
		TempMoy []*float64 `json:"temperature_2m_mean"` // moyenne journalière de l'air
	} `json:"daily"`
}

// MeteoEnLot renvoie la météo de chaque point (même ordre que la liste reçue).
// Un point dont le lot a échoué reçoit des mesures indisponibles.
func MeteoEnLot(ctx context.Context, points []Point) []MeteoPoint {
	res := make([]MeteoPoint, len(points))
	for i := range res {
		res[i].Vent = modele.Indisponible(sourceMeteo, "Open-Meteo injoignable")
		res[i].AirMoyen7j = res[i].Vent
	}

	// On travaille sur des indices ("0", "1"…) pour réutiliser enLots.
	indices := make([]string, len(points))
	for i := range points {
		indices[i] = fmt.Sprint(i)
	}
	pourChaqueLot(enLots(indices, TailleLotOpenMeteo), func(lot []string) {
		var lats, lons []string
		var pos []int
		for _, s := range lot {
			var i int
			fmt.Sscan(s, &i)
			pos = append(pos, i)
			lats = append(lats, fmt.Sprintf("%.4f", points[i].Lat))
			lons = append(lons, fmt.Sprintf("%.4f", points[i].Lon))
		}
		// past_days=7 : les 7 jours passés + aujourd'hui (incomplet, ignoré).
		url := fmt.Sprintf("%s/v1/forecast?latitude=%s&longitude=%s&current=wind_speed_10m&daily=temperature_2m_mean&past_days=7&forecast_days=1&wind_speed_unit=kmh",
			OpenMeteoURL, strings.Join(lats, ","), strings.Join(lons, ","))

		var rep []reponseMeteoPoint
		if len(pos) == 1 {
			// Pour un seul point, Open-Meteo renvoie un objet et non une liste.
			var un reponseMeteoPoint
			if err := getJSONLot(ctx, url, &un); err != nil {
				return
			}
			rep = []reponseMeteoPoint{un}
		} else if err := getJSONLot(ctx, url, &rep); err != nil {
			return
		}

		for k, r := range rep {
			if k >= len(pos) {
				break
			}
			i := pos[k] // chaque lot écrit dans des cases différentes de res : pas de conflit
			date, _ := time.Parse("2006-01-02T15:04", r.Current.Time)
			res[i].Vent = mesureMeteo(r.Current.WindSpeed, "km/h", date)
			res[i].AirMoyen7j = moyenne7Jours(r.Daily.TempMoy, date)
		}
	})
	return res
}

// moyenne7Jours fait la moyenne des 7 premières valeurs journalières (les jours passés complets).
func moyenne7Jours(valeurs []*float64, date time.Time) modele.Mesure {
	if len(valeurs) < 7 {
		return modele.Indisponible(sourceMeteo, "historique de température de l'air incomplet")
	}
	somme := 0.0
	for _, v := range valeurs[:7] {
		if v == nil {
			return modele.Indisponible(sourceMeteo, "historique de température de l'air incomplet")
		}
		somme += *v
	}
	return modele.Mesure{Disponible: true, Valeur: math.Round(somme/7*10) / 10, Unite: "°C", Date: date, Source: sourceMeteo}
}
