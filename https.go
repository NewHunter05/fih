// Gestion du HTTPS (connexion chiffrée).
//
// Le HTTPS a besoin d'un certificat : un fichier qui prouve l'identité du site.
// Deux cas :
//   - CERT_FILE et KEY_FILE sont définis (variables d'environnement) : on utilise
//     ce vrai certificat (par exemple un certificat Let's Encrypt sur un serveur) ;
//   - sinon : on fabrique au démarrage un certificat "auto-signé" pour localhost.
//     La connexion est bien chiffrée, mais le navigateur ne connaît pas ce
//     certificat et affiche un avertissement la première fois (il suffit de
//     cliquer sur "Paramètres avancés" puis "Continuer vers localhost").
//
// Pour un hébergeur qui gère lui-même le HTTPS (Fly.io, Render…), on lance le
// site avec HTTPS=non : il répond alors en HTTP simple derrière l'hébergeur.
package main

import (
	"crypto/ecdsa"     // type de clé de chiffrement
	"crypto/elliptic"  // courbe utilisée par la clé
	"crypto/rand"      // nombres aléatoires sûrs
	"crypto/tls"       // HTTPS
	"crypto/x509"      // format des certificats
	"crypto/x509/pkix" // nom inscrit dans le certificat
	"log"              // messages dans le terminal
	"math/big"         // grand nombre (numéro de série du certificat)
	"net"              // adresses IP
	"net/http"         // serveur web
	"os"               // variables d'environnement
	"time"             // durée de validité
)

// demarrerServeur lance le serveur web sur le port donné, en HTTPS sauf si HTTPS=non.
// Cette fonction ne rend la main qu'en cas d'erreur.
func demarrerServeur(port string, mux http.Handler) error {
	// Cas 1 : HTTP simple (le HTTPS est géré par l'hébergeur).
	if os.Getenv("HTTPS") == "non" {
		log.Printf("Site lancé sur http://localhost:%s", port)
		return http.ListenAndServe(":"+port, mux)
	}

	serveur := &http.Server{Addr: ":" + port, Handler: mux}

	// Cas 2 : un vrai certificat est fourni.
	cert, cle := os.Getenv("CERT_FILE"), os.Getenv("KEY_FILE")
	if cert != "" && cle != "" {
		log.Printf("Site lancé sur https://localhost:%s (certificat %s)", port, cert)
		return serveur.ListenAndServeTLS(cert, cle)
	}

	// Cas 3 : certificat auto-signé fabriqué à l'instant.
	certificat, err := certificatAutoSigne()
	if err != nil {
		return err
	}
	serveur.TLSConfig = &tls.Config{Certificates: []tls.Certificate{certificat}}
	log.Printf("Site lancé sur https://localhost:%s (certificat auto-signé)", port)
	// Chemins vides : le certificat est déjà dans TLSConfig.
	return serveur.ListenAndServeTLS("", "")
}

// certificatAutoSigne crée en mémoire un certificat valable 1 an pour
// localhost et 127.0.0.1. Il est refait à chaque démarrage : rien n'est écrit sur le disque.
func certificatAutoSigne() (tls.Certificate, error) {
	cle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	numero, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return tls.Certificate{}, err
	}
	modele := x509.Certificate{
		SerialNumber: numero,
		Subject:      pkix.Name{Organization: []string{"Ça mord ? (développement)"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	// Auto-signé : le certificat est signé par sa propre clé.
	der, err := x509.CreateCertificate(rand.Reader, &modele, &modele, &cle.PublicKey, cle)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: cle}, nil
}
