// Package catalogue gère la liste des rivières (toutes les stations
// Hub'Eau de France) et des poissons, ainsi que la recherche dedans.
//
// Ce fichier s'occupe des RIVIÈRES :
//   - téléchargement de toutes les stations de mesure depuis Hub'Eau ;
//   - enregistrement dans un fichier cache pour ne pas tout retélécharger ;
//   - association de chaque station à une sonde de température proche ;
//   - recherche d'une station à partir d'un texte tapé par l'utilisateur.
package catalogue

import (
	"context"       // pour limiter la durée d'un téléchargement
	"encoding/json" // pour lire/écrire le fichier cache
	"fmt"           // pour construire des textes (Sprintf, Errorf)
	"log"           // pour écrire des messages dans le terminal
	"math"          // pour le calcul de distance GPS
	"os"            // pour lire/écrire des fichiers
	"path/filepath" // pour construire des chemins de fichiers (Windows/Linux/Mac)
	"strings"       // pour manipuler des chaînes de caractères
	"sync"          // pour protéger les données partagées entre goroutines
	"time"          // pour les durées et les dates

	"peche/api"       // pour appeler Hub'Eau
	"peche/modele"    // types partagés (Riviere…)
	"peche/recherche" // recherche tolérante aux fautes
)

// Rayon maximal (en km) pour associer une sonde de température à une station de débit.
// Au-delà, la température mesurée ne serait plus représentative de l'endroit choisi.
const distanceMaxSondeKm = 30

// Durée pendant laquelle la liste téléchargée est réutilisée sans être retéléchargée.
// Les stations changent rarement : une semaine suffit largement.
const dureeValiditeCache = 7 * 24 * time.Hour

// riviereIndexee associe une rivière à ses mots déjà découpés.
// On prépare ces mots une seule fois au chargement, au lieu de les recalculer
// à chaque frappe de l'utilisateur : la recherche est beaucoup plus rapide.
type riviereIndexee struct {
	R              modele.Riviere
	mots           []string // tous les mots utiles (rivière, lieu, station, département)
	motsPrincipaux []string // seulement les mots du nom de la rivière (bonus de score)
}

// EtatRivieres décrit d'où vient la liste actuellement utilisée.
// Il est affiché sur la page (ex : "liste réduite en attendant").
type EtatRivieres struct {
	Pret     bool   // une liste (même réduite) est disponible
	Complete bool   // true = toutes les stations de France
	Message  string // affiché si la liste est réduite ou en cours de chargement
	Nombre   int    // nombre de stations dans la liste
}

// Variables partagées par tout le package.
// Plusieurs goroutines y accèdent en même temps (le serveur web qui répond
// aux visiteurs + le téléchargement en arrière-plan) : on les protège donc
// avec un verrou "lecteurs/écrivain" (RWMutex).
//   - RLock/RUnlock : plusieurs lectures en même temps sont autorisées ;
//   - Lock/Unlock   : une écriture bloque tout le monde le temps de la modification.
var (
	mu       sync.RWMutex
	rivieres []riviereIndexee
	parID    = map[string]int{} // code station -> position dans "rivieres" (recherche rapide)
	etat     = EtatRivieres{Message: "Chargement de la liste des rivières…"}
)

// Etat renvoie l'état actuel de la liste des rivières.
func Etat() EtatRivieres {
	mu.RLock()
	defer mu.RUnlock() // "defer" : sera exécuté à la sortie de la fonction
	return etat
}

// remplacer installe une nouvelle liste de rivières (et son état).
// On prépare tout AVANT de prendre le verrou, pour le garder le moins longtemps possible.
func remplacer(liste []modele.Riviere, e EtatRivieres) {
	idx := make([]riviereIndexee, len(liste))
	ids := make(map[string]int, len(liste))
	for i, r := range liste {
		idx[i] = riviereIndexee{
			R:              r,
			mots:           recherche.Mots(r.Nom + " " + r.Lieu + " " + r.Station + " " + r.Departement),
			motsPrincipaux: recherche.Mots(r.Nom),
		}
		ids[r.ID] = i
	}
	e.Pret = true
	e.Nombre = len(liste)

	// Remplacement en une seule fois, sous verrou.
	mu.Lock()
	rivieres, parID, etat = idx, ids, e
	mu.Unlock()
}

// ChargerRivieres prépare la liste des rivières :
//  1. depuis le fichier cache s'il est récent ;
//  2. sinon en téléchargeant toutes les stations depuis Hub'Eau ;
//  3. en dernier recours : ancien cache, puis petite liste de secours.
//
// Si le téléchargement échoue, il est retenté en arrière-plan toutes les 5 minutes.
// La fonction rend la main tout de suite : le site démarre sans attendre le téléchargement.
func ChargerRivieres(dossierCache string, secours []modele.Riviere) {
	fichier := filepath.Join(dossierCache, "rivieres.json")

	// Cas 1 : un cache récent existe -> on l'utilise et c'est fini.
	cache, dateCache, errCache := lireCache(fichier)
	if errCache == nil && time.Since(dateCache) < dureeValiditeCache {
		remplacer(cache, EtatRivieres{Complete: true})
		log.Printf("%d stations chargées depuis le cache", len(cache))
		return
	}

	// En attendant le téléchargement, on met une liste temporaire :
	// l'ancien cache s'il existe (même périmé), sinon la liste de secours (Gironde).
	if errCache == nil {
		remplacer(cache, EtatRivieres{Complete: true})
	} else {
		remplacer(secours, EtatRivieres{Message: "Chargement de toutes les rivières de France en cours… (liste réduite en attendant)"})
	}

	// Cas 2 : téléchargement dans une goroutine (tâche en arrière-plan).
	// Le mot-clé "go" lance la fonction en parallèle du reste du programme.
	go func() {
		for { // boucle infinie : on recommence tant que le téléchargement échoue
			// On laisse 3 minutes maximum au téléchargement.
			ctx, annuler := context.WithTimeout(context.Background(), 3*time.Minute)
			liste, err := Telecharger(ctx)
			annuler() // libère les ressources du contexte

			if err == nil {
				// Succès : on installe la liste complète et on l'enregistre sur le disque.
				remplacer(liste, EtatRivieres{Complete: true})
				log.Printf("%d stations téléchargées depuis Hub'Eau", len(liste))
				if err := ecrireCache(fichier, liste); err != nil {
					log.Printf("cache non enregistré : %v", err)
				}
				return // fin de la goroutine
			}

			// Échec : on prévient dans le terminal et sur la page, puis on attend 5 minutes.
			log.Printf("téléchargement des stations impossible : %v (nouvel essai dans 5 min)", err)
			if errCache != nil { // seulement si on est sur la liste de secours
				mu.Lock()
				etat.Message = "La liste complète des rivières n'a pas pu être chargée (Hub'Eau indisponible). Liste réduite à la Gironde, nouvel essai dans quelques minutes."
				mu.Unlock()
			}
			time.Sleep(5 * time.Minute)
		}
	}()
}

// ---------- Téléchargement ----------

// stationHydro correspond à une station dans la réponse de l'API Hydrométrie.
// Les balises `json:"..."` indiquent le nom du champ dans le JSON.
// Les pointeurs (*string, *float64) permettent de savoir si une valeur
// est absente (null dans le JSON) : le pointeur vaut alors nil.
type stationHydro struct {
	Code        string   `json:"code_station"`
	Libelle     string   `json:"libelle_station"`
	CoursEau    *string  `json:"libelle_cours_eau"`
	Commune     *string  `json:"libelle_commune"`
	CodeDep     *string  `json:"code_departement"`
	Departement *string  `json:"libelle_departement"`
	Lon         *float64 `json:"longitude_station"`
	Lat         *float64 `json:"latitude_station"`
}

// sondeTemp correspond à une sonde dans la réponse de l'API Température.
// Attention : les noms des champs GPS sont différents de ceux de l'API Hydrométrie.
type sondeTemp struct {
	Code     string   `json:"code_station"`
	Libelle  string   `json:"libelle_station"`
	CoursEau *string  `json:"libelle_cours_eau"`
	Lon      *float64 `json:"longitude"`
	Lat      *float64 `json:"latitude"`
}

// page est la forme commune des réponses paginées de Hub'Eau.
// [T any] en fait un type "générique" : on peut l'utiliser pour des pages
// de stations (page[stationHydro]) comme pour des pages de sondes (page[sondeTemp]).
type page[T any] struct {
	Count int     `json:"count"` // nombre total de résultats
	Data  []T     `json:"data"`  // résultats de cette page
	Next  *string `json:"next"`  // lien vers la page suivante (nil s'il n'y en a pas)
}

// Telecharger récupère toutes les stations hydrométriques en service et
// leur associe la sonde de température la plus proche sur le même cours d'eau.
func Telecharger(ctx context.Context) ([]modele.Riviere, error) {
	// 1. Les stations de débit / hauteur (environ 4 200). "fields" limite les champs
	//    renvoyés à ceux dont on a besoin : la réponse est beaucoup plus légère.
	stations, err := toutesLesPages[stationHydro](ctx,
		"/api/v2/hydrometrie/referentiel/stations?en_service=true&format=json"+
			"&fields=code_station,libelle_station,libelle_cours_eau,libelle_commune,code_departement,libelle_departement,longitude_station,latitude_station")
	if err != nil {
		return nil, fmt.Errorf("stations hydrométriques : %w", err)
	}

	// 2. Les sondes de température (environ 900). Elles sont un bonus :
	//    si l'appel échoue, on continue sans elles.
	sondes, err := toutesLesPages[sondeTemp](ctx,
		"/api/v1/temperature/station?format=json&fields=code_station,libelle_station,libelle_cours_eau,longitude,latitude")
	if err != nil {
		log.Printf("sondes de température non chargées : %v", err)
		sondes = nil
	}

	// 3. On assemble le tout.
	return construireRivieres(stations, sondes), nil
}

// toutesLesPages télécharge page après page (1 000 résultats par page)
// jusqu'à ce qu'il n'y ait plus de page suivante.
func toutesLesPages[T any](ctx context.Context, chemin string) ([]T, error) {
	const taille = 1000
	var tout []T
	// Limite de sécurité : 30 pages maximum (30 000 résultats), pour ne jamais boucler sans fin.
	for numero := 1; numero <= 30; numero++ {
		var p page[T]
		url := fmt.Sprintf("%s%s&size=%d&page=%d", api.HubEauURL, chemin, taille, numero)
		if err := api.GetJSONSansCache(ctx, url, &p); err != nil {
			return nil, err
		}
		tout = append(tout, p.Data...) // "..." ajoute tous les éléments de p.Data
		// Dernière page : pas de lien "next", ou page incomplète.
		if p.Next == nil || len(p.Data) < taille {
			return tout, nil
		}
	}
	return tout, nil
}

// construireRivieres transforme les stations brutes de l'API en rivières
// utilisables par le site, et cherche une sonde de température pour chacune.
func construireRivieres(stations []stationHydro, sondes []sondeTemp) []modele.Riviere {
	// On range d'abord les sondes par nom de cours d'eau (normalisé, sans accents).
	// Ainsi, pour une station de "La Loire", on ne compare qu'avec les sondes de la Loire
	// au lieu de parcourir les 900 sondes à chaque fois.
	sondesParCours := map[string][]sondeTemp{}
	for _, s := range sondes {
		if s.CoursEau == nil || s.Lat == nil || s.Lon == nil {
			continue // sonde inutilisable : pas de rivière ou pas de coordonnées
		}
		cle := recherche.Normaliser(*s.CoursEau)
		sondesParCours[cle] = append(sondesParCours[cle], s)
	}

	var liste []modele.Riviere
	for _, s := range stations {
		// Sans coordonnées GPS, impossible d'interroger Open-Meteo : on ignore la station.
		if s.Lat == nil || s.Lon == nil || s.Code == "" {
			continue
		}

		// Nom de la rivière : champ dédié, sinon déduit du libellé de la station.
		nom := texte(s.CoursEau)
		if nom == "" {
			nom = nettoyerLibelle(s.Libelle)
		}

		// Lieu : pris dans le libellé (garde les accents), sinon nom de la commune.
		lieu := lieuDepuisLibelle(s.Libelle)
		if lieu == "" {
			lieu = titre(texte(s.Commune))
		}
		if dep := texte(s.CodeDep); dep != "" {
			lieu += " (" + dep + ")" // ex : "Orléans (45)"
		}

		r := modele.Riviere{
			ID:           s.Code,
			Nom:          nom,
			Lieu:         lieu,
			Station:      s.Libelle,
			Departement:  titre(texte(s.Departement)),
			Latitude:     *s.Lat, // "*" lit la valeur pointée (on a vérifié qu'elle n'est pas nil)
			Longitude:    *s.Lon,
			StationDebit: s.Code,
		}

		// Recherche de la sonde de température la plus proche sur le même cours d'eau.
		if s.CoursEau != nil {
			meilleure, dMin := -1, math.Inf(1) // -1 = aucune trouvée ; distance de départ infinie
			candidates := sondesParCours[recherche.Normaliser(*s.CoursEau)]
			for i, so := range candidates {
				if d := distanceKm(*s.Lat, *s.Lon, *so.Lat, *so.Lon); d < dMin {
					meilleure, dMin = i, d
				}
			}
			// On ne garde la sonde que si elle est assez proche.
			if meilleure >= 0 && dMin <= distanceMaxSondeKm {
				so := candidates[meilleure]
				r.StationTemperature = so.Code
				// On prévient l'utilisateur si la sonde n'est pas exactement au même endroit.
				if dMin >= 1 {
					r.NoteTemperature = fmt.Sprintf("Température de l'eau mesurée à %.0f km de la station (%s).", dMin, so.Libelle)
				}
			}
		}
		liste = append(liste, r)
	}
	return liste
}

// ---------- Recherche ----------

// Suggestion est ce que renvoie l'autocomplétion (envoyée en JSON au navigateur).
type Suggestion struct {
	ID     string `json:"id"`     // identifiant à renvoyer au serveur (code station ou id poisson)
	Titre  string `json:"titre"`  // texte principal (ex : "La Garonne")
	Detail string `json:"detail"` // texte secondaire (ex : "Langon (33) · La Garonne à Langon")
}

// ChercherRivieres renvoie les n stations qui correspondent le mieux au texte tapé.
func ChercherRivieres(texte string, n int) []Suggestion {
	mots := recherche.Mots(texte)
	if len(mots) == 0 {
		return nil // rien de tapé (ou seulement des articles) : pas de suggestion
	}
	mu.RLock() // lecture de la liste partagée
	defer mu.RUnlock()

	// On note chaque station ; seules celles avec un score > 0 correspondent.
	var res []recherche.Resultat
	for i, r := range rivieres {
		if s := recherche.Score(mots, r.mots, r.motsPrincipaux); s > 0 {
			res = append(res, recherche.Resultat{Indice: i, Score: s})
		}
	}

	// On garde les n meilleures et on les transforme en suggestions.
	var sugg []Suggestion
	for _, x := range recherche.Trier(res, n) {
		r := rivieres[x.Indice].R
		sugg = append(sugg, Suggestion{ID: r.ID, Titre: r.Nom, Detail: r.Lieu + " · " + r.Station})
	}
	return sugg
}

// RiviereParID renvoie la station correspondant à un code.
// Le booléen vaut false si le code est inconnu.
func RiviereParID(id string) (modele.Riviere, bool) {
	mu.RLock()
	defer mu.RUnlock()
	i, ok := parID[id]
	if !ok {
		return modele.Riviere{}, false
	}
	return rivieres[i].R, true
}

// ---------- Fichier cache ----------

// fichierCache est le contenu du fichier cache/rivieres.json.
// On y garde la date pour savoir quand le retélécharger.
type fichierCache struct {
	Date     time.Time        `json:"date"`
	Rivieres []modele.Riviere `json:"rivieres"`
}

// lireCache lit le fichier cache. Renvoie une erreur s'il n'existe pas ou est invalide.
func lireCache(chemin string) ([]modele.Riviere, time.Time, error) {
	b, err := os.ReadFile(chemin)
	if err != nil {
		return nil, time.Time{}, err // fichier absent (premier lancement)
	}
	var f fichierCache
	if err := json.Unmarshal(b, &f); err != nil || len(f.Rivieres) == 0 {
		return nil, time.Time{}, fmt.Errorf("cache invalide")
	}
	return f.Rivieres, f.Date, nil
}

// ecrireCache enregistre la liste sur le disque (en créant le dossier si besoin).
func ecrireCache(chemin string, liste []modele.Riviere) error {
	// 0o755 / 0o644 : droits d'accès classiques (lecture pour tous, écriture pour le propriétaire).
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(fichierCache{Date: time.Now(), Rivieres: liste})
	if err != nil {
		return err
	}
	return os.WriteFile(chemin, b, 0o644)
}

// ---------- Outils ----------

// texte renvoie la chaîne pointée sans espaces autour, ou "" si le pointeur est nil.
func texte(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// nettoyerLibelle transforme "[La Gironde] à Pauillac" en "La Gironde".
// Sert quand l'API ne donne pas de nom de cours d'eau.
func nettoyerLibelle(s string) string {
	// Nom entre crochets en début de libellé.
	if i := strings.Index(s, "]"); strings.HasPrefix(s, "[") && i > 0 {
		return s[1:i]
	}
	// Sinon : tout ce qui est avant " à ".
	if i := strings.Index(s, " à "); i > 0 {
		return s[:i]
	}
	return s
}

// lieuDepuisLibelle extrait "Orléans" de "La Loire à Orléans [Pont Royal] - Station X".
// Le libellé garde les accents, contrairement au nom de commune (en majuscules).
func lieuDepuisLibelle(s string) string {
	i := strings.Index(s, " à ")
	if i < 0 {
		return "" // pas de " à " : on ne sait pas extraire le lieu
	}
	lieu := s[i+len(" à "):] // tout ce qui suit " à "

	// On coupe avant les précisions éventuelles : " [", " - " ou " (".
	for _, sep := range []string{" [", " - ", " ("} {
		if j := strings.Index(lieu, sep); j > 0 {
			lieu = lieu[:j]
		}
	}
	lieu = strings.TrimSpace(lieu)

	// Majuscule à la première lettre : "la Réole" -> "La Réole".
	// On passe par []rune (liste de caractères) car une lettre accentuée
	// occupe plusieurs octets dans une chaîne Go.
	if r := []rune(lieu); len(r) > 0 {
		r[0] = []rune(strings.ToUpper(string(r[0])))[0]
		lieu = string(r)
	}
	return lieu
}

// titre transforme "SAINT-JEAN-DE-LUZ" en "Saint-Jean-De-Luz".
// Un texte qui n'est pas entièrement en majuscules est laissé tel quel.
func titre(s string) string {
	if s == "" || strings.ToUpper(s) != s {
		return s
	}
	r := []rune(strings.ToLower(s))
	debut := true // true = la prochaine lettre commence un mot
	for i, c := range r {
		if debut {
			r[i] = []rune(strings.ToUpper(string(c)))[0]
		}
		// Un nouveau mot commence après un espace, un tiret ou une apostrophe.
		debut = c == ' ' || c == '-' || c == '\''
	}
	return string(r)
}

// distanceKm calcule la distance à vol d'oiseau entre deux points GPS
// avec la formule de haversine (la Terre est considérée comme une sphère).
func distanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const rayonTerre = 6371.0 // km
	rad := math.Pi / 180      // conversion degrés -> radians
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * rayonTerre * math.Asin(math.Sqrt(a))
}

// ToutesRivieres renvoie une copie de la liste complète des stations
// (utilisée par le classement de la page d'accueil).
func ToutesRivieres() []modele.Riviere {
	mu.RLock()
	defer mu.RUnlock()
	liste := make([]modele.Riviere, len(rivieres))
	for i, r := range rivieres {
		liste[i] = r.R
	}
	return liste
}
