// Ce fichier s'occupe des POISSONS : préparation de la liste et recherche.
// La liste elle-même vient du fichier data/poissons.json (chargé par main.go).
package catalogue

import (
	"peche/modele"
	"peche/recherche"
)

// poissonIndexe associe un poisson à ses mots déjà découpés (comme pour les rivières).
type poissonIndexe struct {
	P              modele.Poisson
	mots           []string // nom + autres noms (ex : "chevesne", "chevaine", "cabot")
	motsPrincipaux []string // seulement le nom officiel (bonus de score)
}

// Liste des poissons prête pour la recherche.
// Elle est remplie une seule fois au démarrage puis seulement lue :
// pas besoin de verrou, contrairement à la liste des rivières.
var poissons []poissonIndexe

// ChargerPoissons prépare la liste des poissons pour la recherche.
func ChargerPoissons(liste []modele.Poisson) {
	poissons = nil
	for _, p := range liste {
		// On met le nom et tous les autres noms dans un même texte,
		// pour que "chevaine" trouve bien le chevesne.
		texte := p.Nom
		for _, a := range p.AutresNoms {
			texte += " " + a
		}
		poissons = append(poissons, poissonIndexe{
			P:              p,
			mots:           recherche.Mots(texte),
			motsPrincipaux: recherche.Mots(p.Nom),
		})
	}
}

// NombrePoissons renvoie le nombre d'espèces disponibles (affiché sur la page).
func NombrePoissons() int { return len(poissons) }

// ChercherPoissons renvoie les poissons qui correspondent au texte tapé.
// Sans texte, tous les poissons sont renvoyés (liste affichée au clic sur le champ).
func ChercherPoissons(texte string, n int) []Suggestion {
	mots := recherche.Mots(texte)
	var sugg []Suggestion

	// Champ vide : on propose toute la liste, dans l'ordre du fichier JSON.
	if len(mots) == 0 {
		for _, p := range poissons {
			sugg = append(sugg, suggestionPoisson(p.P))
		}
		return sugg
	}

	// Sinon : on note chaque poisson et on garde les meilleurs.
	var res []recherche.Resultat
	for i, p := range poissons {
		if s := recherche.Score(mots, p.mots, p.motsPrincipaux); s > 0 {
			res = append(res, recherche.Resultat{Indice: i, Score: s})
		}
	}
	for _, x := range recherche.Trier(res, n) {
		sugg = append(sugg, suggestionPoisson(poissons[x.Indice].P))
	}
	return sugg
}

// suggestionPoisson transforme un poisson en suggestion (titre = nom, détail = famille).
func suggestionPoisson(p modele.Poisson) Suggestion {
	return Suggestion{ID: p.ID, Titre: p.Nom, Detail: p.Famille}
}

// PoissonParID renvoie le poisson correspondant à un identifiant (ex : "brochet").
// Le booléen vaut false si l'identifiant est inconnu.
// Une simple boucle suffit : il n'y a que quelques dizaines de poissons.
func PoissonParID(id string) (modele.Poisson, bool) {
	for _, p := range poissons {
		if p.P.ID == id {
			return p.P, true
		}
	}
	return modele.Poisson{}, false
}

// TousPoissons renvoie la liste des poissons, dans l'ordre du fichier JSON.
func TousPoissons() []modele.Poisson {
	liste := make([]modele.Poisson, len(poissons))
	for i, p := range poissons {
		liste[i] = p.P
	}
	return liste
}
