// Package classement calcule le "Top 10" des coins de pêche par famille de
// poissons, affiché sur la page d'accueil.
//
// Fonctionnement :
//   - le calcul tourne en arrière-plan au démarrage, puis toutes les 6 heures ;
//   - pour chaque station de France métropolitaine, on récupère en quelques
//     requêtes groupées (voir api/lots.go) : l'évolution du débit, le vent et la
//     température de l'air des 7 derniers jours ;
//   - la température de l'eau est MESURÉE si une sonde proche a publié une valeur
//     récente, sinon ESTIMÉE à partir de l'air (voir EstimerTempEau) ;
//   - chaque station reçoit, pour chaque famille, le score du poisson de cette
//     famille le mieux adapté (même calcul que la page de résultat) ;
//   - on garde les 10 meilleures, avec une seule station par cours d'eau ;
//   - le résultat est enregistré dans cache/classement.json : au redémarrage,
//     le dernier classement s'affiche tout de suite, sans attendre un nouveau calcul.
//
// Différence avec la page de résultat : là-bas, on n'utilise que des mesures
// réelles. Ici, une estimation est nécessaire car la plupart des sondes de
// température ne publient pas en continu ; elle est signalée sur la page.
package classement

import (
	"context"
	"encoding/json" // pour enregistrer le classement dans le cache
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"peche/api"
	"peche/catalogue"
	"peche/modele"
	"peche/recherche"
	"peche/score"
)

// Réglages du classement.
const (
	TailleTop       = 10               // nombre de coins par famille
	Intervalle      = 6 * time.Hour    // fréquence de mise à jour
	DureeMaxCalcul  = 20 * time.Minute // délai maximal d'un calcul complet
	PasGrilleMeteo  = 0.25             // degrés : les stations proches partagent la même météo
	attenteRivieres = 30 * time.Second
)

// Entree est une ligne du classement.
type Entree struct {
	Rang        int
	Riviere     modele.Riviere
	Poisson     modele.Poisson // espèce de la famille la mieux adaptée à cet endroit
	Score       int
	Classe      string  // classe CSS (excellent, bon, moyen, mauvais)
	TempEau     float64 // °C
	TempEstimee bool    // true = estimée à partir de l'air, false = mesurée
	Vent        float64 // km/h
}

// Famille regroupe le top d'une famille de poissons.
type Famille struct {
	Nom     string
	Entrees []Entree
}

// Etat est ce que la page d'accueil affiche.
type Etat struct {
	Pret      bool      // au moins un calcul a abouti
	EnCours   bool      // un calcul est en train de tourner
	CalculeA  time.Time // date du dernier calcul réussi
	NbStation int       // nombre de stations comparées
	Familles  []Famille
}

var (
	mu      sync.RWMutex
	etat    = Etat{EnCours: true}
	fichier string // chemin du fichier cache (cache/classement.json)
)

// Actuel renvoie le dernier classement calculé.
func Actuel() Etat {
	mu.RLock()
	defer mu.RUnlock()
	return etat
}

// Demarrer affiche le dernier classement enregistré (s'il existe), puis lance
// le calcul en arrière-plan et le répète toutes les 6 heures.
func Demarrer(dossierCache string) {
	fichier = filepath.Join(dossierCache, "classement.json")

	// 1. Dernier classement enregistré : affiché immédiatement.
	attente := time.Duration(0) // délai avant le premier calcul
	if e, err := lireCache(fichier); err == nil {
		age := time.Since(e.CalculeA)
		e.EnCours = age >= Intervalle // un calcul démarre tout de suite seulement s'il est périmé
		mu.Lock()
		etat = e
		mu.Unlock()
		log.Printf("classement chargé depuis le cache (calculé il y a %s)", age.Round(time.Minute))
		// Encore récent : on attendra qu'il ait 6 heures pour le recalculer.
		if age < Intervalle {
			attente = Intervalle - age
		}
	}

	// 2. Calculs en arrière-plan.
	go func() {
		time.Sleep(attente)
		// On attend (5 minutes au plus) que la liste complète des rivières soit chargée.
		for i := 0; i < 10 && !catalogue.Etat().Complete; i++ {
			time.Sleep(attenteRivieres)
		}
		for {
			mettreAJour()
			time.Sleep(Intervalle)
		}
	}()
}

// lireCache lit le classement enregistré. Erreur si le fichier est absent ou invalide.
func lireCache(chemin string) (Etat, error) {
	var e Etat
	b, err := os.ReadFile(chemin)
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal(b, &e); err != nil || !e.Pret {
		return Etat{}, os.ErrInvalid
	}
	return e, nil
}

// ecrireCache enregistre le classement sur le disque.
func ecrireCache(chemin string, e Etat) error {
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return os.WriteFile(chemin, b, 0o644)
}

// mettreAJour fait un calcul complet et installe le résultat.
func mettreAJour() {
	mu.Lock()
	etat.EnCours = true
	mu.Unlock()

	debut := time.Now()
	ctx, annuler := context.WithTimeout(context.Background(), DureeMaxCalcul)
	stations := recupererStations(ctx, catalogue.ToutesRivieres())
	annuler()
	familles := Classer(catalogue.TousPoissons(), stations)

	mu.Lock()
	defer mu.Unlock()
	etat.EnCours = false
	if len(stations) == 0 {
		log.Printf("classement : aucune station exploitable (API indisponibles ?)")
		return // on garde l'ancien classement s'il y en a un
	}
	etat = Etat{Pret: true, CalculeA: time.Now(), NbStation: len(stations), Familles: familles}
	log.Printf("classement : %d stations comparées en %s", len(stations), time.Since(debut).Round(time.Second))
	if fichier != "" {
		if err := ecrireCache(fichier, etat); err != nil {
			log.Printf("classement non enregistré : %v", err)
		}
	}
}

// Station est une station avec les conditions nécessaires au classement.
type Station struct {
	Riviere     modele.Riviere
	Conditions  modele.Conditions
	TempEstimee bool
}

// recupererStations interroge les API pour toutes les stations de métropole
// et renvoie celles dont toutes les données utiles sont disponibles.
func recupererStations(ctx context.Context, rivieres []modele.Riviere) []Station {
	// 1. On ne garde que la métropole : les poissons du site sont ceux d'eau douce de métropole.
	var liste []modele.Riviere
	for _, r := range rivieres {
		if EnMetropole(r.Latitude, r.Longitude) && r.StationDebit != "" {
			liste = append(liste, r)
		}
	}

	// 2. Débit / hauteur, par lots.
	conds := make(map[string]*modele.Conditions, len(liste))
	for _, r := range liste {
		conds[r.StationDebit] = &modele.Conditions{}
	}
	api.RecupererHydroEnLot(ctx, conds)

	// 3. Météo : une seule requête par case de grille (≈ 25 km), partagée par les stations de la case.
	caseDe := map[api.Point]int{} // case -> position dans "points"
	var points []api.Point
	for _, r := range liste {
		p := caseGrille(r.Latitude, r.Longitude)
		if _, ok := caseDe[p]; !ok {
			caseDe[p] = len(points)
			points = append(points, p)
		}
	}
	meteo := api.MeteoEnLot(ctx, points)

	// 4. Vraies températures de l'eau (rares, mais prioritaires sur l'estimation).
	vuSonde := map[string]bool{}
	var sondes []string
	for _, r := range liste {
		if r.StationTemperature != "" && !vuSonde[r.StationTemperature] {
			vuSonde[r.StationTemperature] = true
			sondes = append(sondes, r.StationTemperature)
		}
	}
	mesurees := api.TemperaturesEnLot(ctx, sondes)

	// 5. Assemblage : on écarte les stations auxquelles il manque une donnée.
	var res []Station
	for _, r := range liste {
		c := *conds[r.StationDebit]
		m := meteo[caseDe[caseGrille(r.Latitude, r.Longitude)]]
		if !m.Vent.Disponible || (!c.VariationDebit.Disponible && !c.VariationHauteur.Disponible) {
			continue
		}
		c.Vent = m.Vent
		s := Station{Riviere: r}
		if t, ok := mesurees[r.StationTemperature]; ok {
			c.TempEau = t
		} else if m.AirMoyen7j.Disponible {
			c.TempEau = modele.Mesure{Disponible: true, Valeur: EstimerTempEau(m.AirMoyen7j.Valeur),
				Unite: "°C", Date: m.AirMoyen7j.Date, Source: "estimation (air Open-Meteo)"}
			s.TempEstimee = true
		} else {
			continue
		}
		s.Conditions = c
		res = append(res, s)
	}
	return res
}

// EstimerTempEau estime la température d'une rivière à partir de la température
// moyenne de l'air des 7 derniers jours, avec la relation linéaire de
// Stefan et Preud'homme (1993, Water Resources Bulletin 29(1)) : eau ≈ 5 + 0,75 × air.
// C'est une approximation (±2 à 3 °C) : elle ignore l'altitude, les sources,
// la fonte des neiges ou les barrages. L'eau liquide ne descend pas sous 0 °C.
func EstimerTempEau(airMoyen float64) float64 {
	return math.Round(math.Max(0, 5+0.75*airMoyen)*10) / 10
}

// EnMetropole indique si un point GPS est en France métropolitaine (Corse comprise).
func EnMetropole(lat, lon float64) bool {
	return lat > 41 && lat < 51.5 && lon > -5.5 && lon < 10
}

// caseGrille arrondit une position au multiple de PasGrilleMeteo le plus proche.
func caseGrille(lat, lon float64) api.Point {
	arr := func(x float64) float64 { return math.Round(x/PasGrilleMeteo) * PasGrilleMeteo }
	return api.Point{Lat: arr(lat), Lon: arr(lon)}
}

// Classer construit le top de chaque famille à partir des stations.
// C'est une fonction "pure" (aucun appel réseau) : elle est facile à tester.
func Classer(poissons []modele.Poisson, stations []Station) []Famille {
	// Familles dans l'ordre du fichier poissons.json.
	var noms []string
	parFamille := map[string][]modele.Poisson{}
	for _, p := range poissons {
		if _, ok := parFamille[p.Famille]; !ok {
			noms = append(noms, p.Famille)
		}
		parFamille[p.Famille] = append(parFamille[p.Famille], p)
	}

	var familles []Famille
	for _, nom := range noms {
		// candidat : une entrée + un critère de départage (écart à l'optimum).
		type candidat struct {
			e     Entree
			ecart float64
		}
		var cands []candidat
		for _, s := range stations {
			var meilleur *candidat
			for _, p := range parFamille[nom] {
				r := score.Calculer(p, s.Conditions)
				if !r.Disponible {
					continue
				}
				c := candidat{
					e: Entree{Riviere: s.Riviere, Poisson: p, Score: r.Score, Classe: r.Classe,
						TempEau: s.Conditions.TempEau.Valeur, TempEstimee: s.TempEstimee, Vent: s.Conditions.Vent.Valeur},
					ecart: math.Abs(s.Conditions.TempEau.Valeur - (p.TempOptMin+p.TempOptMax)/2),
				}
				if meilleur == nil || c.e.Score > meilleur.e.Score || (c.e.Score == meilleur.e.Score && c.ecart < meilleur.ecart) {
					meilleur = &c
				}
			}
			if meilleur != nil {
				cands = append(cands, *meilleur)
			}
		}

		// Tri : meilleur score, puis température la plus proche du milieu de l'optimum,
		// puis vent le plus faible, puis code station (pour un ordre stable).
		sort.Slice(cands, func(i, j int) bool {
			a, b := cands[i], cands[j]
			if a.e.Score != b.e.Score {
				return a.e.Score > b.e.Score
			}
			if a.ecart != b.ecart {
				return a.ecart < b.ecart
			}
			if a.e.Vent != b.e.Vent {
				return a.e.Vent < b.e.Vent
			}
			return a.e.Riviere.ID < b.e.Riviere.ID
		})

		// Top 10, une seule station par cours d'eau (sinon la même rivière occuperait tout le podium).
		f := Famille{Nom: nom}
		vu := map[string]bool{}
		for _, c := range cands {
			cle := recherche.Normaliser(c.e.Riviere.Nom)
			if vu[cle] {
				continue
			}
			vu[cle] = true
			c.e.Rang = len(f.Entrees) + 1
			f.Entrees = append(f.Entrees, c.e)
			if len(f.Entrees) == TailleTop {
				break
			}
		}
		familles = append(familles, f)
	}
	return familles
}
