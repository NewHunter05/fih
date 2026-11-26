// Package modele contient les types (structures de données) partagés par tout le site.
// Les autres packages (api, catalogue, score) les utilisent tous : les définir
// ici évite les dépendances circulaires entre packages.
package modele

import "time"

// Mesure représente une donnée récupérée depuis une API.
// Si Disponible vaut false, Valeur ne doit PAS être utilisée :
// Raison explique pourquoi la donnée manque (on n'invente jamais de valeur).
type Mesure struct {
	Disponible bool      // true si la donnée existe et est assez récente
	Valeur     float64   // la valeur mesurée (n'a de sens que si Disponible)
	Unite      string    // ex : "°C", "km/h", "m³/s"
	Date       time.Time // date de la mesure (zéro si inconnue)
	Raison     string    // explication si indisponible (affichée sur la page)
	Source     string    // "Open-Meteo" ou "Hub'Eau"
}

// Indisponible construit une mesure absente avec sa raison.
// Exemple : modele.Indisponible("Hub'Eau", "aucune sonde de température")
func Indisponible(source, raison string) Mesure {
	return Mesure{Disponible: false, Source: source, Raison: raison}
}

// Conditions regroupe toutes les données récupérées pour une rivière.
// Chaque champ est une Mesure : il peut donc être disponible ou non.
type Conditions struct {
	TempEau           Mesure // °C (Hub'Eau)
	Debit             Mesure // m³/s (Hub'Eau)
	VariationDebit    Mesure // % sur 24 h (calculée à partir de Hub'Eau)
	Hauteur           Mesure // m (Hub'Eau), utilisée si le débit n'est pas publié
	VariationHauteur  Mesure // cm sur 24 h
	Vent              Mesure // km/h (Open-Meteo)
	Rafales           Mesure // km/h (Open-Meteo)
	Pression          Mesure // hPa au niveau de la mer (Open-Meteo)
	VariationPression Mesure // hPa sur 24 h (calculée à partir d'Open-Meteo)
}

// Riviere décrit un point de mesure (station hydrométrique) sur un cours d'eau.
// Les balises `json:"..."` servent à lire/écrire le fichier cache et la liste de secours.
type Riviere struct {
	ID                 string  `json:"id"`                  // code de la station Hub'Eau (unique)
	Nom                string  `json:"nom"`                 // nom du cours d'eau (ex : "La Loire")
	Lieu               string  `json:"lieu"`                // ex : "Orléans (45)"
	Station            string  `json:"station"`             // libellé complet de la station
	Departement        string  `json:"departement"`         // ex : "Loiret"
	Latitude           float64 `json:"latitude"`            // coordonnées GPS, envoyées à Open-Meteo
	Longitude          float64 `json:"longitude"`           //
	StationDebit       string  `json:"station_debit"`       // code station pour le débit / la hauteur
	StationTemperature string  `json:"station_temperature"` // code de la sonde de température ("" si aucune proche)
	NoteTemperature    string  `json:"note_temperature"`    // précision affichée (ex : sonde à 5 km)
}

// Poisson décrit une espèce et ses tolérances thermiques, tirées de
// publications scientifiques (voir SourceTemperature).
// Les données viennent du fichier data/poissons.json.
type Poisson struct {
	ID              string   `json:"id"`               // identifiant technique (ex : "truite-fario")
	Nom             string   `json:"nom"`              // nom affiché (ex : "Truite fario")
	NomScientifique string   `json:"nom_scientifique"` // ex : "Salmo trutta"
	AutresNoms      []string `json:"autres_noms"`      // noms courants utilisés pour la recherche
	Famille         string   `json:"famille"`          // ex : "Salmonidés"
	Description     string   `json:"description"`
	Remarque        string   `json:"remarque"` // ex : réglementation particulière ("" si aucune)

	// Température de l'eau (°C) pour l'adulte :
	// - TempOptMin à TempOptMax : plage optimale publiée ;
	// - TempMax : limite haute de résistance publiée (stress puis mort au-delà).
	TempOptMin float64 `json:"temp_opt_min"`
	TempOptMax float64 `json:"temp_opt_max"`
	TempMax    float64 `json:"temp_max"`

	// Référence(s) bibliographique(s) d'où viennent ces températures.
	SourceTemperature string `json:"source_temperature"`
}
