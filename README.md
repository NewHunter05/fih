# Ça mord ? — Conditions de pêche en temps réel

Site web en Go qui indique, avec un score sur 100, si les conditions sont favorables
à la pêche d'un poisson sur une rivière de France.

- **Toutes les rivières de France** : les ~4 200 stations hydrométriques en service de Hub'Eau
  (métropole et outre-mer), téléchargées au premier lancement puis gardées en cache 7 jours.
- **26 poissons d'eau douce**, avec des tolérances thermiques tirées de publications scientifiques.
- **Saisie libre avec suggestions** : tolère les accents, les majuscules, les articles et les fautes
  de frappe (« garone », « brohcet », « chevaine »…).

Les données sont réelles :
- **Open-Meteo** : vent, rafales, pression atmosphérique et son évolution sur 24 h ;
- **Hub'Eau** : débit (ou, à défaut, hauteur d'eau) et son évolution sur 24 h, température de
  l'eau si une sonde existe à moins de 30 km sur le même cours d'eau.

Quand une donnée manque ou est trop ancienne, elle est affichée comme **Indisponible**, avec la raison.
Elle est retirée du calcul, sans être estimée.

## Lancer le site

```bash
go run .
```
Puis ouvrir https://localhost:8443. Aucune dépendance externe (Go 1.22 minimum).

Le site est servi en **HTTPS** (voir `https.go`) :
- par défaut, un certificat auto-signé est créé au démarrage. Le navigateur affiche un
  avertissement la première fois : « Paramètres avancés » puis « Continuer vers localhost » ;
- avec un vrai certificat : définir `CERT_FILE` et `KEY_FILE` (chemins des fichiers .pem) ;
- chez un hébergeur qui gère déjà le HTTPS (Fly.io, Render…) : lancer avec `HTTPS=non`.

Au tout premier lancement, la liste des stations est téléchargée en arrière-plan (quelques secondes).
En attendant, une petite liste de secours (Gironde) est utilisée. La liste est ensuite enregistrée
dans le dossier `cache/`. Supprime ce dossier pour forcer une mise à jour.

Tests :
```bash
go test ./...
```

## Organisation du code

| Dossier | Rôle |
|---|---|
| `main.go` | Serveur HTTP, page, endpoint `/api/suggestions`, appel des API en parallèle |
| `modele/` | Types partagés (`Mesure`, `Conditions`, `Riviere`, `Poisson`) |
| `api/` | Appels à Open-Meteo et Hub'Eau : nouvelles tentatives, cache, fraîcheur des mesures |
| `catalogue/` | Liste des stations de France (téléchargement, cache disque) et des poissons |
| `recherche/` | Recherche tolérante aux fautes (normalisation, distance de Levenshtein) |
| `score/` | Calcul du score et des explications |
| `classement/` | Top 10 des coins de pêche par famille (page d'accueil) |
| `https.go` | Démarrage en HTTPS (certificat auto-signé ou fourni) |
| `data/` | Profils des poissons, liste de secours des rivières |
| `templates/`, `static/` | Page HTML, CSS et JavaScript (autocomplétion) |

## Erreurs 502

Une erreur 502 (« Bad Gateway ») vient du service appelé (Hub'Eau ou Open-Meteo) : il est
momentanément surchargé. Le site :
- retente automatiquement jusqu'à 3 fois (après 0,5 s puis 1,5 s) en cas d'erreur 429 ou 5xx ;
- garde les réponses en cache 10 minutes, pour ne pas rappeler les API à chaque clic ;
- ne demande que les données des 26 dernières heures (requêtes plus légères) ;
- si l'erreur persiste, affiche la donnée comme indisponible avec la raison, sans planter.

## Calcul du score

| Critère | Poids | Nature | Origine des valeurs |
|---|---|---|---|
| Température de l'eau | 60 % | scientifique | Plage optimale et limite haute publiées pour chaque espèce (voir sources) |
| Évolution du débit (ou de la hauteur) sur 24 h | 25 % | empirique | Seuils choisis par le site (±15 % de débit, ±5 cm de hauteur) |
| Vent | 15 % | pratique | Seuils choisis par le site (idéal < 20 km/h, nul à 50 km/h) |
| Pression atmosphérique | 0 % | non utilisée | Affichée seulement : pas d'effet direct démontré sur les poissons |

Note de température : 100 dans la plage optimale publiée, baisse linéaire jusqu'à 0 à la limite
haute publiée. Sous l'optimum, baisse linéaire jusqu'à 0 à 0 °C : ce seuil bas est un choix du site, faute de valeur
comparable dans les sources pour toutes les espèces.

Les critères indisponibles sont retirés, et les poids restants sont réajustés.
En dessous de 2 critères disponibles, aucun score n'est affiché.

## Classement de la page d'accueil

La page d'accueil affiche le **Top 10 des coins de pêche pour chaque famille de poissons**.
- Il est calculé en arrière-plan au démarrage, puis toutes les 6 heures, sur toutes les stations de métropole.
  Les données sont demandées par lots (50 stations ou 100 points GPS par requête, voir `api/lots.go`)
  pour ne pas envoyer des milliers de requêtes.
- Pour chaque station et chaque famille, on garde le score du poisson de la famille le mieux adapté.
  Une seule station par cours d'eau. Les stations sans débit/hauteur ou sans vent sont écartées.
- **Température de l'eau estimée** : la plupart des sondes Hub'Eau ne publient pas en continu, et sans
  température tous les poissons auraient le même score. Elle est donc estimée à partir de la température
  moyenne de l'air sur 7 jours (Open-Meteo) : eau ≈ 5 + 0,75 × air (Stefan & Preud'homme, 1993), à ±2–3 °C.
  Une vraie mesure récente est utilisée quand elle existe. C'est la seule exception à la règle
  « aucune valeur inventée », et elle est signalée sur la page (symbole ≈).
- Le résultat est enregistré dans `cache/classement.json` : au redémarrage, le dernier classement
  s'affiche immédiatement, puis il est recalculé quand il a plus de 6 heures.

## Sources des températures

- **Souchon Y. & Tissot L. (2012).** *Synthesis of thermal tolerances of the common freshwater fish species in large
  Western Europe rivers.* Knowledge and Management of Aquatic Ecosystems, 405, 03. https://doi.org/10.1051/kmae/2012008
  (tableau III, stade adulte) : brochet, perche, silure, grémille, brème commune, gardon, chevesne, barbeau,
  vandoise, goujon, ablette, perche soleil, limite haute du sandre.
- **Elliott J.M. (1981).** *Some aspects of thermal stress on freshwater teleosts.* In Pickering A.D. (éd.), Stress and Fish,
  Academic Press (tableau I) : truites, saumon, ombre, omble de fontaine, carpe, amour blanc, tanche, rotengle,
  vairon, optimum du sandre.
- **Environment Agency (2008).** Rapport SCHO1008BOUE, d'après Elliott & Elliott : limite haute (létale en 7 jours)
  de la truite (25 °C) et du saumon (28 °C).
- **Tidwell et al. (2001)**, Kentucky State University, et **Storms (1986)**, Proc. SEAFWA 40 : black-bass.
- La source exacte de chaque espèce est indiquée dans `data/poissons.json` et affichée sur le site.

Espèces retirées faute de données fiables : aspe, ide mélanote, carassin, hotu, poisson-chat, mulet porc.

## Limites connues

- Les plages de température sont des optimums physiologiques (croissance, survie). Elles indiquent quand le
  poisson est en forme, pas une probabilité de touche.
- Les tableaux des articles ont été lus à partir des PDF. Certaines valeurs (notamment ablette, sandre) diffèrent
  d'une source à l'autre : c'est signalé dans la source de l'espèce.
- Les espèces protégées ou dont la pêche est interdite (anguille, esturgeon, alose…) ne sont pas proposées.
- Beaucoup de sondes de température Hub'Eau ne publient pas en continu. Ce critère est donc souvent indisponible,
  et le score est alors signalé comme peu fiable.
