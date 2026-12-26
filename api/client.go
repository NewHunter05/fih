// Package api contient les appels aux API Open-Meteo et Hub'Eau.
//
// Ce fichier contient la partie COMMUNE à toutes les requêtes :
//   - adresse des API (modifiable pour les tests) ;
//   - cache mémoire de 10 minutes ;
//   - nouvelles tentatives automatiques en cas d'erreur temporaire (502, 503…) ;
//   - lecture du JSON.
package api

import (
	"context"       // pour annuler une requête trop longue
	"encoding/json" // pour décoder le JSON
	"errors"        // pour reconnaître un type d'erreur (errors.As)
	"fmt"           // pour construire les messages d'erreur
	"io"            // pour lire le corps de la réponse
	"net/http"      // client HTTP
	"os"            // pour lire les variables d'environnement
	"sync"          // pour protéger le cache (accès en parallèle)
	"time"          // durées
)

// URL de base des API. Elles peuvent être remplacées par des variables
// d'environnement (utile pour les tests avec un faux serveur).
var (
	OpenMeteoURL = envOu("OPEN_METEO_URL", "https://api.open-meteo.com")
	HubEauURL    = envOu("HUBEAU_URL", "https://hubeau.eaufrance.fr")
)

// Maintenant renvoie l'heure actuelle. C'est une variable (et pas un appel
// direct à time.Now) pour pouvoir fixer l'heure dans les tests.
var Maintenant = time.Now

// Client HTTP partagé. Le Timeout évite qu'une requête bloque indéfiniment
// si une API ne répond pas.
var client = &http.Client{Timeout: 15 * time.Second}

// clientLots sert aux requêtes groupées du classement (api/lots.go) : elles
// portent sur des dizaines de stations et peuvent mettre plus longtemps à répondre.
var clientLots = &http.Client{Timeout: 90 * time.Second}

// Réglages contre les erreurs temporaires (502, 503, 504...).
// Ce sont des variables pour que les tests puissent raccourcir les attentes.
var (
	NbTentatives = 3                                                                // 1 essai + 2 nouvelles tentatives
	Attentes     = []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond} // pause avant chaque nouvelle tentative
	DureeCache   = 10 * time.Minute                                                 // durée de vie d'une réponse en cache
)

// envOu renvoie la variable d'environnement "cle", ou "defaut" si elle n'existe pas.
func envOu(cle, defaut string) string {
	if v := os.Getenv(cle); v != "" {
		return v
	}
	return defaut
}

// ---------- Cache mémoire ----------
// Les mêmes données ne changent pas d'une minute à l'autre : garder les
// réponses quelques minutes évite de solliciter les API à chaque clic
// (et donc de déclencher des 502 quand elles sont chargées).

// entreeCache est une réponse mémorisée avec sa date d'expiration.
type entreeCache struct {
	corps  []byte    // réponse brute (JSON)
	expire time.Time // au-delà, la réponse n'est plus utilisée
}

var (
	cache   = map[string]entreeCache{} // clé = URL complète de la requête
	cacheMu sync.Mutex                 // verrou : plusieurs visiteurs peuvent lire/écrire en même temps
)

// lireCache renvoie la réponse mémorisée pour une URL, si elle existe et n'a pas expiré.
func lireCache(url string) ([]byte, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	e, ok := cache[url]
	if !ok || time.Now().After(e.expire) {
		return nil, false
	}
	return e.corps, true
}

// ecrireCache mémorise une réponse pour DureeCache.
func ecrireCache(url string, corps []byte) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	// Nettoyage simple des entrées expirées, pour que le cache ne grossisse pas sans fin.
	for k, e := range cache {
		if time.Now().After(e.expire) {
			delete(cache, k)
		}
	}
	cache[url] = entreeCache{corps: corps, expire: time.Now().Add(DureeCache)}
}

// ViderCache efface le cache (utilisé par les tests).
func ViderCache() {
	cacheMu.Lock()
	cache = map[string]entreeCache{}
	cacheMu.Unlock()
}

// ---------- Requêtes ----------

// erreurTemporaire signale une erreur qui vaut la peine d'être retentée
// (service surchargé, réseau coupé…), par opposition à une erreur définitive
// (requête invalide, ressource inexistante…).
type erreurTemporaire struct{ msg string }

// Error permet à erreurTemporaire d'être utilisée comme une erreur Go classique.
func (e erreurTemporaire) Error() string { return e.msg }

// getJSON fait un GET (avec cache et nouvelles tentatives) et décode le JSON dans dest.
// dest doit être un pointeur vers une structure (ex : &rep).
func getJSON(ctx context.Context, url string, dest any) error {
	return getJSONOptions(ctx, client, url, dest, true)
}

// getJSONSansCache sert aux gros téléchargements (référentiel des stations),
// qu'il serait inutile de garder en mémoire.
func getJSONSansCache(ctx context.Context, url string, dest any) error {
	return getJSONOptions(ctx, client, url, dest, false)
}

// GetJSONSansCache est la version publique (avec majuscule) de getJSONSansCache,
// utilisée par le package catalogue pour télécharger les listes de stations.
// En Go, seuls les noms qui commencent par une majuscule sont visibles hors du package.
func GetJSONSansCache(ctx context.Context, url string, dest any) error {
	return getJSONSansCache(ctx, url, dest)
}

// getJSONOptions fait tout le travail : cache, tentatives, décodage.
func getJSONOptions(ctx context.Context, c *http.Client, url string, dest any, avecCache bool) error {
	// 1. Réponse déjà en cache ? On la renvoie sans appeler l'API.
	if avecCache {
		if corps, ok := lireCache(url); ok {
			return json.Unmarshal(corps, dest)
		}
	}

	// 2. Appel de l'API, avec plusieurs tentatives si l'erreur est temporaire.
	var corps []byte
	var err error
	for i := 0; i < NbTentatives; i++ {
		corps, err = getUneFois(ctx, c, url)

		// On s'arrête si ça a marché, ou si l'erreur est définitive.
		// errors.As vérifie si "err" est une erreurTemporaire.
		var tmp erreurTemporaire
		if err == nil || !errors.As(err, &tmp) {
			break
		}

		// Erreur temporaire : on attend un peu avant de réessayer
		// (sauf après la dernière tentative).
		if i < len(Attentes) && i < NbTentatives-1 {
			select {
			case <-time.After(Attentes[i]): // la pause est terminée
			case <-ctx.Done(): // ou le délai global est dépassé : on abandonne
				return fmt.Errorf("délai dépassé")
			}
		}
	}
	if err != nil {
		return err
	}

	// 3. Décodage du JSON dans la structure fournie.
	if err := json.Unmarshal(corps, dest); err != nil {
		return fmt.Errorf("réponse illisible")
	}

	// 4. Mise en cache (seulement si le JSON est valide).
	if avecCache {
		ecrireCache(url, corps)
	}
	return nil
}

// getUneFois fait UNE requête HTTP GET et renvoie le corps de la réponse.
// Elle classe les erreurs en temporaires (à retenter) ou définitives.
func getUneFois(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	// Un User-Agent clair permet aux gestionnaires de l'API de savoir qui les appelle.
	req.Header.Set("User-Agent", "peche-site-etudiant/2.0")

	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("délai dépassé") // c'est nous qui avons abandonné
		}
		return nil, erreurTemporaire{"service injoignable"} // problème réseau : on retentera
	}
	defer resp.Body.Close() // toujours fermer le corps de la réponse

	switch {
	// Succès. Hub'Eau répond 206 (Partial Content) quand il reste d'autres pages :
	// tous les codes 2xx sont donc acceptés.
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		corps, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, erreurTemporaire{"réponse interrompue"}
		}
		return corps, nil

	// 429 (trop de requêtes) ou 5xx (502, 503, 504…) : le service est surchargé
	// ou en maintenance. Ce n'est pas notre faute : on retentera.
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil, erreurTemporaire{fmt.Sprintf("service momentanément indisponible (erreur %d)", resp.StatusCode)}

	// Autres codes (400, 404…) : la requête elle-même est refusée, inutile de retenter.
	default:
		return nil, fmt.Errorf("requête refusée (erreur %d)", resp.StatusCode)
	}
}
