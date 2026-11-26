// Package score calcule une note sur 100 à partir des conditions mesurées.
//
// Principe : chaque critère reçoit une note de 0 à 100 et un poids.
// Si une donnée est indisponible, le critère est retiré et les poids
// restants sont réajustés : on ne remplace jamais une donnée manquante
// par une valeur inventée.
//
// Les critères n'ont pas tous la même solidité :
//   - température de l'eau : plages publiées dans des articles scientifiques
//     (voir data/poissons.json) ;
//   - évolution du débit / du niveau : règle empirique (une crue rend l'eau
//     trouble et le courant fort) ;
//   - vent : critère pratique (confort et précision du lancer).
//
// La pression atmosphérique est affichée mais n'entre PAS dans le score :
// les études qui l'ont testée n'ont pas trouvé d'effet direct sur les poissons.
package score

import (
	"fmt"
	"math"
	"strings"

	"peche/modele"
)

// Poids des critères (en %). La température, seule appuyée sur des
// mesures scientifiques, pèse le plus.
const (
	PoidsTemperature = 60.0
	PoidsDebit       = 25.0
	PoidsVent        = 15.0
)

// Règles empiriques (choix du site, non issus d'une publication).
const (
	VentIdealMax      = 20.0 // km/h : en dessous, le vent ne gêne pas
	VentMax           = 50.0 // km/h : au-delà, pêche très difficile
	DebitStablePct    = 15.0 // ±15 % en 24 h : débit considéré comme stable
	HauteurStableCm   = 5.0  // ±5 cm en 24 h : niveau considéré comme stable
	PenaliteCruePct   = 1.4  // points perdus par % de hausse du débit au-delà du seuil
	PenaliteCrueCm    = 2.0  // points perdus par cm de hausse au-delà du seuil
	NoteMinimaleDecru = 40.0 // une baisse du niveau est peu pénalisante
)

// CriteresMin est le nombre minimum de critères disponibles pour afficher un score.
const CriteresMin = 2

// Critere est le détail d'un critère dans le résultat.
type Critere struct {
	Nom         string
	Nature      string // "scientifique", "empirique" ou "pratique"
	Disponible  bool
	Note        int     // 0 à 100
	Poids       float64 // poids prévu (en %)
	PoidsReel   float64 // poids après réajustement (en %)
	Explication string
	Raison      string // si indisponible
}

// Resultat est le score final.
type Resultat struct {
	Disponible bool // false si pas assez de données
	Score      int
	Verdict    string
	Classe     string // classe CSS : excellent, bon, moyen, mauvais
	NbCriteres int
	NbTotal    int
	Criteres   []Critere
	Message    string
}

// Calculer renvoie le score du poisson p pour les conditions c.
func Calculer(p modele.Poisson, c modele.Conditions) Resultat {
	// 1. On note chaque critère séparément (de 0 à 100).
	criteres := []Critere{
		critereTemperature(p, c),
		critereDebit(c),
		critereVent(c),
	}

	// 2. Moyenne pondérée des critères DISPONIBLES uniquement.
	//    Exemple : température 80 (poids 60) et vent 100 (poids 15), débit absent :
	//    score = (80×60 + 100×15) / (60 + 15) = 84.
	var sommePoids, somme float64
	nb := 0
	for _, cr := range criteres {
		if cr.Disponible {
			sommePoids += cr.Poids
			somme += float64(cr.Note) * cr.Poids
			nb++
		}
	}

	// 3. Poids réels (après réajustement), affichés sur la page pour plus de transparence.
	res := Resultat{NbCriteres: nb, NbTotal: len(criteres)}
	for i := range criteres {
		if criteres[i].Disponible && sommePoids > 0 {
			criteres[i].PoidsReel = math.Round(criteres[i].Poids / sommePoids * 100)
		}
	}
	res.Criteres = criteres

	// 4. Pas assez de données : on refuse de donner un score plutôt que d'en inventer un.
	if nb < CriteresMin || sommePoids == 0 {
		res.Message = fmt.Sprintf("Seulement %d critère(s) disponible(s) sur %d : pas assez de données fiables pour donner un score.", nb, len(criteres))
		res.Classe = "inconnu"
		res.Verdict = "Données insuffisantes"
		return res
	}

	// 5. Score final arrondi, verdict, et message d'avertissement si des données manquent.
	res.Disponible = true
	res.Score = int(math.Round(somme / sommePoids))
	res.Verdict, res.Classe = verdict(res.Score)
	if !criteres[0].Disponible {
		res.Message = "Sans température de l'eau, le score ne repose que sur des critères empiriques (débit, vent) : il est peu fiable."
	} else if nb < len(criteres) {
		res.Message = fmt.Sprintf("Score calculé sur %d critères sur %d : les données manquantes ont été écartées, pas estimées.", nb, len(criteres))
	}
	return res
}

// verdict traduit un score en phrase et en classe CSS (couleur de la jauge).
func verdict(s int) (string, string) {
	switch {
	case s >= 75:
		return "Conditions très favorables", "excellent"
	case s >= 55:
		return "Conditions favorables", "bon"
	case s >= 35:
		return "Conditions moyennes", "moyen"
	default:
		return "Conditions défavorables", "mauvais"
	}
}

// ---------- Critères ----------

// critereTemperature note la température de l'eau selon les plages publiées pour l'espèce
// et rédige une explication lisible.
func critereTemperature(p modele.Poisson, c modele.Conditions) Critere {
	cr := Critere{Nom: "Température de l'eau", Nature: "scientifique", Poids: PoidsTemperature}
	if !c.TempEau.Disponible {
		cr.Raison = c.TempEau.Raison
		return cr
	}
	t := c.TempEau.Valeur
	cr.Disponible = true
	cr.Note = arrondir(NoteTemperature(p, t))

	plage := fmt.Sprintf("%s–%s °C", num(p.TempOptMin), num(p.TempOptMax))
	switch {
	case t >= p.TempOptMin && t <= p.TempOptMax:
		cr.Explication = fmt.Sprintf("%s °C : dans la plage optimale publiée (%s).", num(t), plage)
	case t < p.TempOptMin:
		cr.Explication = fmt.Sprintf("%s °C : sous la plage optimale (%s), poisson moins actif.", num(t), plage)
	case t < p.TempMax:
		cr.Explication = fmt.Sprintf("%s °C : au-dessus de la plage optimale (%s), stress thermique.", num(t), plage)
	default:
		cr.Explication = fmt.Sprintf("%s °C : au-delà de la limite de résistance (%s °C).", num(t), num(p.TempMax))
	}
	return cr
}

// NoteTemperature :
//   - 100 dans la plage optimale publiée ;
//   - baisse linéaire jusqu'à 0 à la limite haute publiée ;
//   - sous l'optimum, baisse linéaire jusqu'à 0 à 0 °C (choix du site :
//     les sources ne donnent pas de limite basse comparable pour toutes les espèces).
func NoteTemperature(p modele.Poisson, t float64) float64 {
	switch {
	case t >= p.TempOptMin && t <= p.TempOptMax:
		return 100
	case t > p.TempOptMax:
		if t >= p.TempMax {
			return 0
		}
		return 100 * (p.TempMax - t) / (p.TempMax - p.TempOptMax)
	default:
		if t <= 0 || p.TempOptMin <= 0 {
			return 0
		}
		return 100 * t / p.TempOptMin
	}
}

// critereDebit note l'évolution du débit sur 24 h :
//   - stable (±15 %) : 100 ;
//   - en hausse : la note baisse de 1,4 point par % au-delà de 15 % (crue = eau trouble) ;
//   - en baisse : légère pénalité, jamais sous 40.
func critereDebit(c modele.Conditions) Critere {
	cr := Critere{Nom: "Évolution du débit", Nature: "empirique", Poids: PoidsDebit}
	if !c.VariationDebit.Disponible {
		// Repli sur la hauteur d'eau si la station ne publie pas de débit.
		if c.VariationHauteur.Disponible {
			return critereHauteur(c.VariationHauteur.Valeur)
		}
		cr.Raison = c.VariationDebit.Raison
		return cr
	}
	v := c.VariationDebit.Valeur
	cr.Disponible = true

	var note float64
	switch {
	case math.Abs(v) <= DebitStablePct:
		note = 100
		cr.Explication = fmt.Sprintf("%s %% en 24 h : débit stable.", signe(v))
	case v > 0:
		note = 100 - (v-DebitStablePct)*PenaliteCruePct
		cr.Explication = fmt.Sprintf("%s %% en 24 h : la rivière monte, risque d'eau trouble.", signe(v))
	default:
		note = math.Max(NoteMinimaleDecru, 100-(-DebitStablePct-v)*0.6)
		cr.Explication = fmt.Sprintf("%s %% en 24 h : la rivière baisse.", signe(v))
	}
	cr.Note = arrondir(note)
	return cr
}

// critereHauteur note l'évolution de la hauteur d'eau (en cm sur 24 h).
func critereHauteur(cm float64) Critere {
	cr := Critere{Nom: "Évolution du niveau d'eau", Nature: "empirique", Poids: PoidsDebit, Disponible: true}
	var note float64
	switch {
	case math.Abs(cm) <= HauteurStableCm:
		note = 100
		cr.Explication = fmt.Sprintf("%s cm en 24 h : niveau stable (débit non publié, hauteur utilisée).", signe(cm))
	case cm > 0:
		note = 100 - (cm-HauteurStableCm)*PenaliteCrueCm
		cr.Explication = fmt.Sprintf("%s cm en 24 h : la rivière monte, risque d'eau trouble.", signe(cm))
	default:
		note = math.Max(NoteMinimaleDecru, 100-(-HauteurStableCm-cm)*0.8)
		cr.Explication = fmt.Sprintf("%s cm en 24 h : la rivière baisse.", signe(cm))
	}
	cr.Note = arrondir(note)
	return cr
}

// critereVent note le vent : 100 jusqu'à 20 km/h, puis baisse linéaire jusqu'à 0 à 50 km/h.
func critereVent(c modele.Conditions) Critere {
	cr := Critere{Nom: "Vent", Nature: "pratique", Poids: PoidsVent}
	if !c.Vent.Disponible {
		cr.Raison = c.Vent.Raison
		return cr
	}
	v := c.Vent.Valeur
	cr.Disponible = true

	var note float64
	switch {
	case v <= VentIdealMax:
		note = 100
		cr.Explication = fmt.Sprintf("%s km/h : vent faible, pêche confortable.", num(v))
	case v >= VentMax:
		note = 0
		cr.Explication = fmt.Sprintf("%s km/h : vent trop fort pour pêcher correctement.", num(v))
	default:
		note = 100 * (VentMax - v) / (VentMax - VentIdealMax)
		cr.Explication = fmt.Sprintf("%s km/h : vent gênant pour lancer (idéal sous %s km/h).", num(v), num(VentIdealMax))
	}
	cr.Note = arrondir(note)
	return cr
}

// ---------- Outils ----------

// arrondir borne une note entre 0 et 100 puis l'arrondit à l'entier le plus proche.
func arrondir(x float64) int {
	return int(math.Round(math.Max(0, math.Min(100, x))))
}

// num formate un nombre à la française (virgule, 1 décimale max).
func num(x float64) string {
	s := fmt.Sprintf("%.1f", x)
	s = strings.TrimSuffix(s, ".0")
	return strings.Replace(s, ".", ",", 1)
}

// signe formate un nombre avec un "+" s'il est positif (ex : "+7" ou "-3,2").
func signe(x float64) string {
	if x > 0 {
		return "+" + num(x)
	}
	return num(x)
}
