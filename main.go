// Site "Ça mord ?" : indique si les conditions sont favorables à la pêche
// d'un poisson donné sur une rivière de France, à partir de données réelles
// (Open-Meteo et Hub'Eau).
//
// Ce fichier est le point d'entrée du programme. Il :
//   - charge les données (poissons, rivières) ;
//   - démarre le serveur web ;
//   - répond aux pages ("/") et à l'autocomplétion ("/api/suggestions").
//
// Lancement : go run .   puis ouvrir https://localhost:8443
package main

import (
	"context"       // pour limiter la durée des appels aux API
	"embed"         // pour inclure les fichiers (HTML, CSS, JSON) dans l'exécutable
	"encoding/json" // pour lire les fichiers JSON et répondre en JSON
	"fmt"           // pour formater les nombres
	"html/template" // moteur de templates HTML (protège contre l'injection de code)
	"io/fs"         // pour extraire le dossier static/ des fichiers embarqués
	"log"           // messages dans le terminal
	"net/http"      // serveur web
	"os"            // variables d'environnement
	"strings"       // manipulation de texte
	"sync"          // WaitGroup : attendre plusieurs goroutines
	"time"          // dates et durées
	_ "time/tzdata" // fuseau Europe/Paris disponible même sous Windows ("_" = import pour son effet seul)

	"peche/api"
	"peche/catalogue"
	"peche/classement"
	"peche/modele"
	"peche/recherche"
	"peche/score"
)

// La ligne "//go:embed" ci-dessous n'est pas un simple commentaire : c'est une
// directive. Elle demande à Go d'inclure les dossiers templates, static et data
// DANS l'exécutable. Le site fonctionne donc même si on le lance depuis un autre dossier.
//
//go:embed templates static data
var fichiers embed.FS

var (
	page     *template.Template                  // template de la page, préparé une seule fois au démarrage
	paris, _ = time.LoadLocation("Europe/Paris") // fuseau horaire pour afficher les dates
)

// DonneesPage est tout ce que le template HTML reçoit pour s'afficher.
type DonneesPage struct {
	// Formulaire
	Etat        catalogue.EtatRivieres // liste des rivières complète ou réduite
	NbPoissons  int
	PoissonID   string   // identifiant choisi dans les suggestions (champ caché)
	PoissonTxt  string   // texte tapé par l'utilisateur
	RiviereID   string   // code station choisi dans les suggestions (champ caché)
	RiviereTxt  string   // texte tapé par l'utilisateur
	Erreur      string   // message d'erreur éventuel
	Corrections []string // ex : « garone » interprété comme « La Garonne »

	// Classement des meilleurs coins par famille (affiché sur l'accueil)
	Classement classement.Etat

	// Résultat (seulement si AResultat vaut true)
	AResultat  bool
	Poisson    modele.Poisson
	Riviere    modele.Riviere
	Conditions modele.Conditions
	Resultat   score.Resultat
	CalculeA   time.Time
}

func main() {
	// 1. Chargement des données embarquées.
	var poissons []modele.Poisson
	var secours []modele.Riviere
	chargerJSON("data/poissons.json", &poissons)
	chargerJSON("data/rivieres-secours.json", &secours)
	catalogue.ChargerPoissons(poissons)

	// 2. Chargement des rivières (cache disque ou téléchargement en arrière-plan).
	dossierCache := os.Getenv("CACHE_DIR")
	if dossierCache == "" {
		dossierCache = "cache"
	}
	catalogue.ChargerRivieres(dossierCache, secours)

	// Classement de la page d'accueil, calculé en arrière-plan (voir classement/).
	classement.Demarrer(dossierCache)

	// 3. Préparation du template. template.Must arrête le programme si le HTML
	//    contient une erreur : mieux vaut le savoir tout de suite qu'à la première visite.
	page = template.Must(template.New("index.html").Funcs(fonctionsTemplate).
		ParseFS(fichiers, "templates/index.html"))

	// Sous-dossier "static" (CSS, JS) servi tel quel au navigateur.
	static, _ := fs.Sub(fichiers, "static")

	// 4. Routes. Depuis Go 1.22, on peut préciser la méthode ("GET ...").
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /api/suggestions", suggestions)
	mux.HandleFunc("GET /{$}", accueil) // "{$}" = uniquement la racine "/", pas "/nimportequoi"

	// 5. Démarrage du serveur en HTTPS (voir https.go).
	//    Port 8443 par défaut, modifiable avec la variable PORT.
	port := os.Getenv("PORT")
	if port == "" {
		port = "8443"
	}
	log.Fatal(demarrerServeur(port, mux)) // bloque tant que le serveur tourne
}

// chargerJSON lit un fichier JSON embarqué et le décode dans dest.
// En cas d'erreur, le programme s'arrête : sans ces données, le site ne peut pas fonctionner.
func chargerJSON(chemin string, dest any) {
	b, err := fichiers.ReadFile(chemin)
	if err != nil {
		log.Fatalf("lecture %s : %v", chemin, err)
	}
	if err := json.Unmarshal(b, dest); err != nil {
		log.Fatalf("JSON invalide dans %s : %v", chemin, err)
	}
}

// suggestions répond à l'autocomplétion du navigateur.
// Exemple : /api/suggestions?type=riviere&q=garo
// Réponse : [{"id":"O972001001","titre":"La Garonne","detail":"Bordeaux (33) · ..."}, ...]
func suggestions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q") // texte tapé

	var res []catalogue.Suggestion
	switch r.URL.Query().Get("type") {
	case "poisson":
		res = catalogue.ChercherPoissons(q, 10)
	case "riviere":
		res = catalogue.ChercherRivieres(q, 10)
	default:
		http.Error(w, "type inconnu", http.StatusBadRequest)
		return
	}
	// On renvoie [] plutôt que null quand il n'y a aucun résultat (plus simple en JavaScript).
	if res == nil {
		res = []catalogue.Suggestion{}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(res)
}

// accueil affiche la page : formulaire seul, ou formulaire + résultat.
func accueil(w http.ResponseWriter, r *http.Request) {
	// Les valeurs du formulaire arrivent dans l'URL (méthode GET) :
	// /?poisson_texte=brochet&poisson=brochet&riviere_texte=...&riviere=...
	q := r.URL.Query()
	d := DonneesPage{
		Etat:       catalogue.Etat(),
		NbPoissons: catalogue.NombrePoissons(),
		PoissonID:  q.Get("poisson"),
		PoissonTxt: strings.TrimSpace(q.Get("poisson_texte")),
		RiviereID:  q.Get("riviere"),
		RiviereTxt: strings.TrimSpace(q.Get("riviere_texte")),
	}

	// Le formulaire a-t-il été envoyé ? (sinon, première visite : rien à calculer)
	envoye := d.PoissonID != "" || d.RiviereID != "" || d.PoissonTxt != "" || d.RiviereTxt != ""
	if !envoye {
		d.Classement = classement.Actuel() // première visite : on affiche le classement
	}
	if envoye {
		p, okP := resoudrePoisson(&d)
		riv, okR := resoudreRiviere(&d)
		switch {
		case !okP && !okR:
			d.Erreur = "Aucun poisson ni aucune rivière ne correspond à ta recherche."
		case !okP:
			d.Erreur = "Aucun poisson ne correspond à « " + d.PoissonTxt + " »."
		case !okR:
			d.Erreur = "Aucune rivière ne correspond à « " + d.RiviereTxt + " »."
		default:
			// Tout est trouvé : on récupère les données et on calcule le score.
			d.AResultat = true
			d.Poisson, d.Riviere = p, riv
			d.Conditions = recupererConditions(r.Context(), riv)
			d.Resultat = score.Calculer(p, d.Conditions)
			d.CalculeA = time.Now()
		}
	}

	// Génération du HTML à partir du template et des données.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, d); err != nil {
		log.Printf("erreur template : %v", err)
	}
}

// resoudrePoisson utilise l'identifiant choisi dans les suggestions,
// ou à défaut le poisson qui ressemble le plus au texte tapé.
// Le pointeur *DonneesPage permet de modifier d (texte corrigé, corrections).
func resoudrePoisson(d *DonneesPage) (modele.Poisson, bool) {
	// Cas 1 : l'utilisateur a cliqué sur une suggestion -> identifiant connu.
	if p, ok := catalogue.PoissonParID(d.PoissonID); ok {
		d.PoissonTxt = p.Nom
		return p, true
	}
	// Cas 2 : rien de tapé.
	if d.PoissonTxt == "" {
		return modele.Poisson{}, false
	}
	// Cas 3 : texte libre -> on prend la meilleure correspondance.
	s := catalogue.ChercherPoissons(d.PoissonTxt, 1)
	if len(s) == 0 {
		return modele.Poisson{}, false
	}
	p, _ := catalogue.PoissonParID(s[0].ID)
	noterCorrection(d, d.PoissonTxt, p.Nom)
	d.PoissonID, d.PoissonTxt = p.ID, p.Nom
	return p, true
}

// resoudreRiviere fait la même chose que resoudrePoisson pour la rivière.
func resoudreRiviere(d *DonneesPage) (modele.Riviere, bool) {
	if r, ok := catalogue.RiviereParID(d.RiviereID); ok {
		if d.RiviereTxt == "" {
			d.RiviereTxt = r.Nom + " — " + r.Lieu
		}
		return r, true
	}
	if d.RiviereTxt == "" {
		return modele.Riviere{}, false
	}
	s := catalogue.ChercherRivieres(d.RiviereTxt, 1)
	if len(s) == 0 {
		return modele.Riviere{}, false
	}
	r, _ := catalogue.RiviereParID(s[0].ID)
	noterCorrection(d, d.RiviereTxt, r.Nom+" à "+r.Lieu)
	d.RiviereID, d.RiviereTxt = r.ID, r.Nom+" — "+r.Lieu
	return r, true
}

// noterCorrection ajoute un message si le texte tapé a été interprété différemment
// (ex : « trute » → Truite fario), pour que l'utilisateur voie ce qui a été choisi.
func noterCorrection(d *DonneesPage, tape, retenu string) {
	if recherche.Normaliser(tape) != recherche.Normaliser(retenu) {
		d.Corrections = append(d.Corrections, fmt.Sprintf("« %s » → %s", tape, retenu))
	}
}

// recupererConditions appelle les API en parallèle (en même temps) pour aller plus vite :
// le temps d'attente total est celui de l'API la plus lente, pas la somme des trois.
func recupererConditions(ctx context.Context, r modele.Riviere) modele.Conditions {
	// 20 secondes maximum pour l'ensemble (tentatives comprises).
	ctx, annuler := context.WithTimeout(ctx, 20*time.Second)
	defer annuler()

	var c modele.Conditions
	var wg sync.WaitGroup // compteur de goroutines à attendre
	wg.Add(3)
	// Chaque fonction écrit dans des champs différents de c : pas de conflit.
	go func() { defer wg.Done(); api.RecupererMeteo(ctx, r, &c) }()
	go func() { defer wg.Done(); api.RecupererDebit(ctx, r, &c) }()
	go func() { defer wg.Done(); api.RecupererTemperature(ctx, r, &c) }()
	wg.Wait() // on attend que les trois soient terminées
	return c
}

// ---------- Fonctions utilisables dans le template ----------
// Dans le HTML, on les appelle ainsi : {{num .Valeur 1}}, {{date .Date}}…

var fonctionsTemplate = template.FuncMap{
	// num : nombre à la française avec n décimales : 12.5 -> "12,5"
	"num": func(x float64, decimales int) string {
		s := fmt.Sprintf("%.*f", decimales, x)
		return strings.Replace(s, ".", ",", 1)
	},
	// signe : comme num, mais avec le signe + pour les valeurs positives : "+3,2"
	"signe": func(x float64, decimales int) string {
		s := fmt.Sprintf("%+.*f", decimales, x)
		return strings.Replace(s, ".", ",", 1)
	},
	// carte : regroupe les infos d'une carte "donnée" pour le sous-template "donnee"
	// (un template ne peut recevoir qu'un seul argument, d'où cette map).
	"carte": func(titre, icone string, m modele.Mesure, decimales int, avecSigne bool) map[string]any {
		return map[string]any{"Titre": titre, "Icone": icone, "M": m, "Dec": decimales, "Signe": avecSigne}
	},
	// date : "26/11 à 10h13" (heure française), ou "" si la date est inconnue
	"date": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.In(paris).Format("02/01 à 15h04")
	},
	// milliers : 4217 -> "4 217"
	"milliers": func(n int) string {
		s := fmt.Sprint(n)
		if len(s) <= 3 {
			return s
		}
		return s[:len(s)-3] + " " + s[len(s)-3:]
	},
}
