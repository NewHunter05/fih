// =====================================================================
// Autocomplétion des champs "Poisson" et "Rivière".
//
// Le serveur Go fait la recherche (tolérante aux fautes) via l'adresse
// /api/suggestions ; ce script se contente :
//   - d'envoyer le texte tapé au serveur ;
//   - d'afficher la liste des suggestions sous le champ ;
//   - de gérer le clavier (flèches, Entrée, Échap) et la souris ;
//   - de remplir le champ caché avec l'identifiant choisi.
//
// Chaque champ a deux <input> : un visible (le texte) et un caché (l'identifiant).
// Si l'utilisateur ne choisit rien dans la liste, le champ caché reste vide et
// le serveur prend la meilleure correspondance du texte tapé.
// =====================================================================

// --- Écran de chargement ---
// À l'envoi du formulaire, le serveur interroge les API avant de répondre :
// on affiche l'écran de chargement (avec le GIF) pendant l'attente.
const ecranChargement = document.getElementById("chargement");
document.querySelector(".formulaire").addEventListener("submit", () => {
  ecranChargement.hidden = false;
});
// Même chose quand on clique sur un coin du classement (sauf ouverture dans un nouvel onglet).
document.querySelectorAll(".top a").forEach((lien) => {
  lien.addEventListener("click", (e) => {
    if (!e.ctrlKey && !e.metaKey && !e.shiftKey && e.button === 0) ecranChargement.hidden = false;
  });
});
// Retour arrière du navigateur : la page peut être restaurée depuis le cache
// avec l'écran encore affiché ; on le cache.
window.addEventListener("pageshow", () => {
  ecranChargement.hidden = true;
});

// --- Onglets du classement (une famille de poissons par onglet) ---
// Un clic sur un onglet affiche son panneau et cache les autres.
document.querySelectorAll('.onglets [role="tab"]').forEach((onglet, _, tous) => {
  onglet.addEventListener("click", () => {
    tous.forEach((o) => {
      const actif = o === onglet;
      o.setAttribute("aria-selected", actif ? "true" : "false");
      document.getElementById(o.getAttribute("aria-controls")).hidden = !actif;
    });
  });
});

// On applique le même comportement à chaque bloc ".champ" de la page.
document.querySelectorAll(".champ").forEach((champ) => {
  // --- Éléments HTML du champ ---
  const type = champ.dataset.type; // "poisson" ou "riviere" (attribut data-type)
  const saisie = champ.querySelector('input[type="text"]'); // texte visible
  const cache = champ.querySelector('input[type="hidden"]'); // identifiant choisi
  const liste = champ.querySelector(".suggestions"); // <ul> des suggestions

  // --- État du champ ---
  let resultats = []; // suggestions actuellement affichées
  let actif = -1; // index de la suggestion surlignée au clavier (-1 = aucune)
  let minuteur = null; // pour attendre la fin de la frappe avant de chercher
  let numeroRequete = 0; // pour ignorer les réponses arrivées en retard

  // Affiche la liste (et le signale aux lecteurs d'écran avec aria-expanded).
  function ouvrir() {
    liste.hidden = false;
    saisie.setAttribute("aria-expanded", "true");
  }

  // Cache la liste.
  function fermer() {
    liste.hidden = true;
    saisie.setAttribute("aria-expanded", "false");
    actif = -1;
  }

  // Construit les <li> de la liste à partir des suggestions reçues.
  function afficher(elements) {
    resultats = elements;
    actif = -1;
    liste.innerHTML = ""; // on vide l'ancienne liste

    // Aucun résultat : on l'indique plutôt que de ne rien afficher.
    if (elements.length === 0) {
      const li = document.createElement("li");
      li.className = "vide";
      li.textContent = "Aucun résultat";
      liste.appendChild(li);
      ouvrir();
      return;
    }

    elements.forEach((s, i) => {
      const li = document.createElement("li");
      li.setAttribute("role", "option"); // accessibilité
      li.id = `${type}-option-${i}`;

      // textContent (et pas innerHTML) : le texte est affiché tel quel,
      // sans risque d'injecter du HTML.
      const titre = document.createElement("strong");
      titre.textContent = s.titre;
      const detail = document.createElement("span");
      detail.textContent = s.detail;
      li.append(titre, detail);

      // mousedown plutôt que click : il arrive AVANT que le champ perde le focus
      // (sinon la liste se fermerait avant que le clic soit pris en compte).
      li.addEventListener("mousedown", (e) => {
        e.preventDefault();
        choisir(i);
      });
      liste.appendChild(li);
    });
    ouvrir();
  }

  // Surligne la suggestion n° i (navigation au clavier).
  function surligner(i) {
    const options = liste.querySelectorAll('[role="option"]');
    options.forEach((o, j) => o.classList.toggle("actif", j === i));
    if (options[i]) {
      options[i].scrollIntoView({ block: "nearest" }); // garde l'option visible dans la liste
      saisie.setAttribute("aria-activedescendant", options[i].id);
    }
    actif = i;
  }

  // Valide la suggestion n° i : remplit le texte visible et l'identifiant caché.
  function choisir(i) {
    const s = resultats[i];
    if (!s) return;
    // Pour une rivière, on affiche "La Garonne — Langon (33)" (le lieu est
    // la partie du détail avant le " · ").
    saisie.value = type === "riviere" ? `${s.titre} — ${s.detail.split(" · ")[0]}` : s.titre;
    cache.value = s.id;
    fermer();
  }

  // Demande les suggestions au serveur pour le texte actuel.
  async function chercher() {
    const texte = saisie.value.trim();
    // Pour les rivières, on attend au moins 2 lettres (plus de 4 000 stations).
    if (type === "riviere" && texte.length < 2) {
      fermer();
      return;
    }
    // Chaque requête reçoit un numéro : si une requête plus récente a été lancée
    // entre-temps, on ignorera la réponse de celle-ci.
    const numero = ++numeroRequete;
    try {
      // encodeURIComponent protège les caractères spéciaux (espaces, accents…).
      const rep = await fetch(`/api/suggestions?type=${type}&q=${encodeURIComponent(texte)}`);
      if (!rep.ok) return;
      const donnees = await rep.json();
      // On n'affiche que la réponse la plus récente, et seulement si le champ a encore le focus.
      if (numero === numeroRequete && document.activeElement === saisie) {
        afficher(donnees);
      }
    } catch {
      // Réseau indisponible : on laisse simplement la saisie libre
      // (le serveur cherchera la meilleure correspondance à l'envoi du formulaire).
    }
  }

  // --- Événements ---

  // À chaque frappe : on oublie l'ancien choix et on relance une recherche
  // 150 ms après la dernière touche (évite une requête par lettre tapée).
  saisie.addEventListener("input", () => {
    cache.value = ""; // le texte a changé : l'ancien choix n'est plus valable
    resultats = []; // les anciennes suggestions ne doivent plus être sélectionnables
    actif = -1;
    clearTimeout(minuteur);
    minuteur = setTimeout(chercher, 150);
  });

  // Au clic dans le champ : on propose des suggestions (tous les poissons si vide).
  saisie.addEventListener("focus", () => {
    if (!cache.value) chercher();
  });

  // En quittant le champ : on ferme la liste (petit délai pour laisser passer un clic).
  saisie.addEventListener("blur", () => setTimeout(fermer, 100));

  // Navigation au clavier dans la liste.
  saisie.addEventListener("keydown", (e) => {
    const n = resultats.length;
    if (e.key === "ArrowDown" && n) {
      e.preventDefault(); // empêche le curseur de bouger dans le champ
      if (liste.hidden) ouvrir();
      surligner((actif + 1) % n); // "% n" : après la dernière, on revient à la première
    } else if (e.key === "ArrowUp" && n) {
      e.preventDefault();
      surligner((actif - 1 + n) % n);
    } else if (e.key === "Enter" && !liste.hidden && actif >= 0) {
      e.preventDefault(); // Entrée choisit la suggestion au lieu d'envoyer le formulaire
      choisir(actif);
    } else if (e.key === "Escape") {
      fermer();
    }
  });
});
