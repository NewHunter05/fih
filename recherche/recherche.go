// Package recherche compare un texte tapé par l'utilisateur à des noms,
// en tolérant les majuscules, les accents, les articles et les fautes de frappe.
//
// Exemples : "garone" trouve "La Garonne", "brohcet" trouve "Brochet",
// "loire orleans" trouve "La Loire à Orléans".
//
// Fonctionnement général :
//  1. on "normalise" les textes (minuscules, sans accents ni ponctuation) ;
//  2. on les découpe en mots en retirant les mots vides ("la", "de"…) ;
//  3. on compare chaque mot tapé aux mots du candidat (identique, début de mot,
//     ou presque identique grâce à la distance de Levenshtein) ;
//  4. on calcule un score : plus il est haut, meilleure est la correspondance.
package recherche

import (
	"sort"    // pour trier les résultats
	"strings" // pour manipuler les chaînes
	"unicode" // pour savoir si un caractère est une lettre ou un chiffre
)

// Mots ignorés pendant la comparaison : ils n'aident pas à distinguer
// deux rivières ("La Loire" et "Loire" doivent correspondre pareil).
var motsVides = map[string]bool{
	"le": true, "la": true, "les": true, "l": true, "de": true, "du": true,
	"des": true, "d": true, "a": true, "au": true, "aux": true, "en": true,
}

// Table de remplacement des lettres accentuées par leur version sans accent.
var accents = strings.NewReplacer(
	"à", "a", "â", "a", "ä", "a", "á", "a", "ã", "a",
	"ç", "c",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i",
	"ô", "o", "ö", "o", "ó", "o",
	"ù", "u", "û", "u", "ü", "u", "ú", "u",
	"ÿ", "y", "œ", "oe", "æ", "ae",
)

// Normaliser met en minuscules, enlève les accents et la ponctuation.
// Exemple : "L'Isle à Abzac" -> "l isle a abzac".
func Normaliser(s string) string {
	s = accents.Replace(strings.ToLower(s))

	// strings.Builder construit une chaîne efficacement, caractère par caractère.
	var b strings.Builder
	for _, r := range s { // r est un "rune" : un caractère (même accentué)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ') // ponctuation, tiret, apostrophe… -> espace
		}
	}
	// strings.Fields découpe sur les espaces (en ignorant les espaces multiples),
	// puis Join recolle avec un seul espace.
	return strings.Join(strings.Fields(b.String()), " ")
}

// Mots découpe un texte en mots utiles (normalisés, sans articles).
// Exemple : "La Grande-Leyre" -> ["grande", "leyre"].
func Mots(s string) []string {
	var res []string
	for _, m := range strings.Fields(Normaliser(s)) {
		if !motsVides[m] {
			res = append(res, m)
		}
	}
	return res
}

// Levenshtein compte le nombre minimum de lettres à ajouter, supprimer ou
// remplacer pour passer de a à b.
// Exemple : Levenshtein("garone", "garonne") = 1 (il manque un "n").
//
// Algorithme classique de programmation dynamique : on remplit un tableau
// ligne par ligne. Pour économiser la mémoire, on ne garde que deux lignes :
// la précédente ("prec") et la courante ("cour").
func Levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prec := make([]int, len(rb)+1)
	cour := make([]int, len(rb)+1)

	// Première ligne : passer de "" aux j premières lettres de b = j ajouts.
	for j := range prec {
		prec[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cour[0] = i // passer des i premières lettres de a à "" = i suppressions
		for j := 1; j <= len(rb); j++ {
			cout := 1 // remplacer une lettre coûte 1…
			if ra[i-1] == rb[j-1] {
				cout = 0 // … sauf si c'est la même lettre
			}
			// On garde la moins chère des trois opérations :
			cour[j] = min(
				prec[j]+1,      // suppression d'une lettre de a
				cour[j-1]+1,    // ajout d'une lettre de b
				prec[j-1]+cout, // remplacement (ou rien si identique)
			)
		}
		prec, cour = cour, prec // la ligne courante devient la précédente
	}
	return prec[len(rb)]
}

// fautesTolerees indique combien de fautes on accepte selon la longueur du mot tapé.
// Sur un mot très court, une seule faute change complètement le sens
// ("lot" vs "lit") : on n'en tolère aucune.
func fautesTolerees(n int) int {
	switch {
	case n <= 3:
		return 0
	case n <= 6:
		return 1
	default:
		return 2
	}
}

// ressemblanceMot renvoie une note de 0 à 1 entre un mot tapé et un mot candidat :
//   - mot identique : 1
//   - début du mot (l'utilisateur n'a pas fini de taper) : 0.9
//   - avec quelques fautes de frappe : entre 0.5 et 0.8
//   - trop différent : 0
func ressemblanceMot(tape, cand string) float64 {
	if tape == cand {
		return 1
	}
	if strings.HasPrefix(cand, tape) { // "garo" est le début de "garonne"
		return 0.9
	}
	n := len([]rune(tape)) // nombre de caractères (et pas d'octets)
	tol := fautesTolerees(n)
	if tol == 0 {
		return 0
	}

	// Cas 1 : faute dans un mot complet ("garone" -> "garonne").
	d := Levenshtein(tape, cand)

	// Cas 2 : faute dans un mot pas encore terminé ("gaor" -> début de "garonne").
	// On compare alors avec le début du candidat, de la même longueur que le mot tapé.
	rc := []rune(cand)
	if len(rc) > n {
		if dp := Levenshtein(tape, string(rc[:n])); dp < d {
			d = dp
		}
	}

	if d > tol {
		return 0 // trop de différences
	}
	// 1 faute -> 0.8 ; 2 fautes -> 0.65
	return 0.8 - 0.15*float64(d-1)
}

// Score compare un texte tapé (déjà découpé en mots) à un candidat découpé en mots.
// Chaque mot tapé doit ressembler à au moins un mot du candidat, sinon le score vaut 0.
// motsPrincipaux reçoit un bonus (ex : le nom de la rivière plutôt que la commune).
func Score(tape []string, cand []string, motsPrincipaux []string) float64 {
	if len(tape) == 0 {
		return 0
	}

	// Pour chaque mot tapé, on cherche le mot du candidat qui lui ressemble le plus.
	total := 0.0
	for _, t := range tape {
		best := 0.0
		for _, c := range cand {
			if s := ressemblanceMot(t, c); s > best {
				best = s
			}
		}
		if best == 0 {
			return 0 // un mot tapé ne correspond à rien : ce candidat est éliminé
		}
		total += best
	}
	// Moyenne des ressemblances, ramenée sur 100.
	score := total / float64(len(tape)) * 100

	// Bonus si le premier mot tapé correspond au début du nom principal :
	// en tapant "loire", on veut d'abord la Loire, avant une station "Saint-X-sur-Loire".
	if len(motsPrincipaux) > 0 && ressemblanceMot(tape[0], motsPrincipaux[0]) >= 0.8 {
		score += 10
	}
	// Léger avantage aux noms courts (correspondance plus précise).
	score -= float64(len(motsPrincipaux)) * 0.3
	return score
}

// Resultat associe la position d'un élément (dans la liste d'origine) à son score.
type Resultat struct {
	Indice int
	Score  float64
}

// Trier classe les résultats du meilleur au moins bon et garde les n premiers.
// SliceStable garde l'ordre d'origine en cas d'égalité (ex : truite fario
// reste avant truite de mer, comme dans le fichier JSON).
func Trier(res []Resultat, n int) []Resultat {
	sort.SliceStable(res, func(i, j int) bool { return res[i].Score > res[j].Score })
	if len(res) > n {
		res = res[:n]
	}
	return res
}
