---
description: "Installez votre panel IPTV OS, connectez-vous et repérez-vous dans l'interface, avec un aperçu de ce que chaque rôle voit et peut faire."
---

# Premiers pas

Ce chapitre explique comment installer votre panel, vous connecter et vous
repérer dans l'interface. Il se termine par un aperçu des rôles : qui voit quoi
et qui peut faire quoi dans le panel.

> **Langue :** les autres chapitres du manuel n'existent pour l'instant qu'en
> anglais. Les liens de cette page mènent aux chapitres anglais.

---

## 1. Les notions en une phrase

| Notion | Ce que c'est |
|---|---|
| **Panel d'administration** | Le panel pour vous et votre équipe. C'est là que vous gérez les chaînes, les lignes, les forfaits, les serveurs et les paramètres. |
| **Panel revendeur** | Un panel séparé pour vos revendeurs. Ils y vendent des lignes contre des crédits et ne voient que leurs propres clients. |
| **Code d'accès** | La partie secrète de l'adresse du panel, p. ex. `https://panel.example.com/<code>/login`. Chacun des deux panels a le sien. |
| **Propriétaire** | Le compte du propriétaire. Il est créé lors de l'installation et peut tout faire. |
| **Équipe** | Tous les comptes qui travaillent dans le panel d'administration : Propriétaire, Administrateur, Personnel, Observateur. |

Bon à savoir :

- Les comptes de l'équipe se connectent **uniquement au panel
  d'administration**, les revendeurs **uniquement au panel revendeur**. Qui
  essaie le mauvais panel reçoit le même message que pour un mot de passe erroné.
- Quand un chapitre indique **Section › Page**, c'est là que vous le trouvez
  dans le menu de gauche.

---

## 2. Installer votre panel

À la toute première ouverture, le panel affiche la page **Configurez votre
panneau**. Vous y créez le compte qui gère ce panel (le **Propriétaire**). Vous
pourrez inviter d'autres administrateurs plus tard sous **Paramètres › Équipe**.

> Le **jeton de configuration** s’affiche une seule fois à la fin de l’installation. Tant que le compte Propriétaire n’existe pas, vous pouvez le réafficher sur le serveur avec `sudo iptvos setup-token`.

Avec un jeton de configuration, procédez ainsi :

1. Saisissez le **Jeton de configuration**. L'icône en forme d'œil
   (**Afficher**) montre ce que vous avez tapé.
2. **Nom d'utilisateur** : 3 à 32 caractères ; lettres, chiffres, point, tiret
   et tiret bas sont autorisés.
3. **E-mail** : c'est par cette adresse que vous pourrez réinitialiser votre mot
   de passe plus tard.
4. **Mot de passe** : au moins 10 caractères. La jauge en dessous l'évalue de
   **Faible** à **Fort**. Une phrase de passe de plusieurs mots est un bon choix.
5. Cliquez sur **Créer le compte et se connecter**.

Vous êtes connecté immédiatement et arrivez sur le tableau de bord. À partir de
là, la page **Configurez votre panneau** n'existe plus : si vous l'ouvrez à
nouveau, vous arrivez sur la page de connexion.

> **Erreur « Le jeton de configuration est incorrect » :** vérifiez que le
> jeton ne contient pas de faute de frappe. Après 10 tentatives échouées en
> 15 minutes, il faut patienter un moment.

---

## 3. Se connecter

La page de connexion se trouve à l'adresse `/<code d'accès>/login`. Saisissez
**Nom d'utilisateur ou e-mail** et **Mot de passe**, puis cliquez sur
**Se connecter**.

Selon les paramètres, vous voyez aussi :

- **« Je ne suis pas un robot »** : la protection anti-spam ALTCHA. Elle
  effectue une courte vérification dans le navigateur, sans pistage et sans
  service tiers. Vous cochez simplement la case.
- **Se connecter avec une clé d'accès** : connexion sans mot de passe avec une
  clé d'accès (p. ex. empreinte digitale, reconnaissance faciale ou clé de
  sécurité). Le bouton n'apparaît que si votre navigateur prend en charge les
  clés d'accès.
- **Mot de passe oublié ?** : n'apparaît que si l'envoi d'e-mails est configuré.

### Authentification à deux facteurs (2FA)

Si vous avez configuré la 2FA ou une clé d'accès (sous **Mon compte**), une
deuxième étape suit le mot de passe :

1. **Code de vérification** : saisissez le code à 6 chiffres de votre
   application d'authentification, puis **Vérifier**.
2. Ou **Utiliser une clé d'accès**.
3. Pas d'accès à l'application ? Choisissez **Utiliser un code de récupération**
   et saisissez l'un de vos codes de récupération. Chaque code ne fonctionne
   qu'une fois.

Vous avez 5 minutes pour cette étape. Ensuite, vous voyez « L'étape de connexion
a expiré » et vous vous reconnectez.

### Mot de passe oublié

1. Sur la page de connexion, cliquez sur **Mot de passe oublié ?**.
2. Saisissez l'adresse e-mail de votre compte et cliquez sur **Envoyer le lien**.
3. Ouvrez le lien de l'e-mail (valable 30 minutes), saisissez **Nouveau mot de
   passe** et **Répéter le mot de passe**, puis **Définir le mot de passe**.

Le panel répond toujours « Consultez votre boîte de réception », même s'il
n'existe aucun compte pour l'adresse. Ainsi, personne ne peut savoir quelles
adresses existent.

### Trop de tentatives

Au-delà de 10 mots de passe erronés pour un compte (ou de 30 tentatives depuis
une même adresse IP) en 15 minutes, le panel se verrouille pendant un moment :
« Trop de tentatives. Veuillez patienter quelques minutes et réessayer. »

### Déconnexion automatique

Sans activité, le panel vous déconnecte au bout d'un certain temps (par défaut :
20 minutes, réglable sous **Paramètres › Sécurité**, **Déconnecter les panneaux
après inactivité**, chapitre [Security](/security), en anglais). Juste avant, il
demande **Toujours là ?** : **Rester connecté** ou **Se déconnecter maintenant**.

---

## 4. L'interface

### Le menu de gauche

Le menu est divisé en sections. Dans le panel d'administration, ce sont :

| Section | Ce que vous y trouvez |
|---|---|
| **Supervision** | Tableau de bord, Serveurs, Suspects de restream, Incidents, Connexions en direct, Statistiques |
| **Clients et ventes** | Clients, Lignes, Forfaits, Boutique, Revendeurs, Modification en masse, Apps, Serveurs VPN |
| **Flux** | Flux en direct, Flux VOD, Chaînes créées, Fournisseurs, EPG, Catégories, Bouquets, Ordre |
| **Bibliothèque** | VOD OS, Films, Séries et tout ce qui concerne les téléchargements |
| **Support et signalements** | Tickets, Signalements |
| **Paramètres** | Paramètres, Équipe, Maintenance, Journal d'audit, Nouveautés, Mon compte |

Vous ne voyez que les entrées que votre rôle peut ouvrir. Certaines
n'apparaissent en outre qu'avec la formule adéquate (p. ex. **Apps**,
**Serveurs VPN**). Les nombres à côté d'une entrée (p. ex. sur **Lignes** ou
**Tickets**) se mettent à jour en direct.

Sur un téléphone, vous ouvrez le menu avec l'icône **Menu** en haut à gauche.

### Groupes avec onglets

Certaines entrées regroupent plusieurs pages, p. ex. **Boutique** (Boutiques,
Paiements, Statistiques de la boutique, Newsletter), **Revendeurs** (Revendeurs,
Rapports revendeurs) et **Maintenance** (Outils, Sauvegardes et mises à jour).
Un clic ouvre la première page. Vous accédez aux autres par les onglets en haut
de la page.

### BETA et ALPHA

- **Bêta** : fonctionne, mais n'a pas encore fait toutes ses preuves.
- **Alpha** : précoce, encore en évolution.

Les badges s'affichent à côté de l'entrée dans le menu.

### Recherche

En haut de chaque page se trouve **Rechercher…**, ou appuyez sur **Ctrl K**
(Mac : **⌘ K**). La recherche trouve :

- les **Pages** du menu,
- des **Actions** comme **Nouvelle ligne**, **Nouvelle chaîne** ou
  **Basculer thème clair / sombre**,
- des **Lignes** par nom d'utilisateur,
- des **Chaînes** par nom.

Utilisez ↑ ↓ pour choisir, ↵ pour ouvrir et Échap pour fermer.

### En haut à droite

- **Langue** : Deutsch, English, Español, Français ou Türkçe. Le choix
  s'applique aussi aux e-mails que vous recevez du panel.
- **Thème** : **Clair**, **Sombre** ou **Système** (suit votre appareil).
- **Lecteur web** : ouvre le lecteur web dans un nouvel onglet.
- Votre nom : ouvre un menu avec votre compte (mène à **Mon compte**) et
  **Se déconnecter**.

Les revendeurs y voient aussi leur solde de crédits.

---

## 5. Rôles : qui voit quoi ?

### L'équipe (panel d'administration)

| Rôle | Ce qu'il peut faire |
|---|---|
| **Propriétaire** | tout, y compris les comptes administrateurs. Seul le Propriétaire voit **Maintenance › Sauvegardes et mises à jour** et modifie les codes d'accès. Les autres comptes de l'équipe qui ouvrent directement l'adresse de la page ne voient qu'une remarque. |
| **Administrateur** | tout, sauf les fonctions du Propriétaire. Crée des revendeurs, mais pas de comptes d'équipe. |
| **Personnel** | membre de l'équipe avec des permissions que vous choisissez par domaine (p. ex. support : lignes et demandes uniquement). |
| **Observateur** | accès en lecture seule, p. ex. pour l'équipe d'assistance. Ne voit ni les mots de passe ni les liens de playlist. |

Pour le **Personnel**, vous choisissez **Aucun**, **Lecture** ou **Modification**
par domaine :

| Domaine | Couvre |
|---|---|
| **Lignes et forfaits** | Clients, prolongation, identifiants |
| **Chaînes** | Chaînes, catégories, bouquets, fournisseurs, EPG |
| **Films et séries** | Bibliothèques, liste de souhaits, téléchargements, chaînes 24/7 |
| **Demandes et signalements** | Demandes de titres et signalements de problèmes des clients |
| **Connexions en direct** | Qui regarde quoi ; déconnecter des spectateurs |
| **Serveurs** | Répartiteurs de charge, état du système |
| **Revendeurs** | Comptes revendeurs et leurs crédits |
| **Paiements** | Commandes, packs de crédits, configuration BTCPay ; ouvre aussi les boutiques |
| **Boutiques** | Boutiques avec leurs pages et domaines |
| **Paramètres** | Paramètres du panel, notifications, journaux |
| **Journal d'audit** | Qui a modifié quoi |

Chaque compte de l'équipe voit le tableau de bord et les statistiques. Chacun
peut modifier son propre **Mon compte**. La création des comptes d'équipe est
expliquée dans le chapitre [Équipe et compte](/team-and-account) (en anglais).

### Les revendeurs (panel revendeur)

Tous les revendeurs ont le même rôle. Ce qu'un revendeur peut faire vient de
son **groupe de revendeurs** (**Paramètres › Groupes de revendeurs**). Un
nouveau panel a trois groupes, que vous pouvez modifier, supprimer ou compléter :

| Groupe | Préréglage |
|---|---|
| **Master Reseller** | traite directement avec vous, peut créer des comptes dans **Reseller**, marque et DNS propres, clés API. |
| **Reseller** | peut créer des comptes dans **Subreseller**, marque et DNS propres, clés API. |
| **Subreseller** | vend des lignes sous la marque et le DNS du compte au-dessus, ne crée pas de comptes. |

L'arbre a une profondeur quelconque. Un revendeur ne gère que les comptes
directement en dessous de lui, voit tout son arbre et fixe le prix en crédits de
chaque forfait pour les comptes en dessous. Les revendeurs créent toujours
les lignes à partir d'un **forfait** (voir le chapitre [Packages](/packages), en
anglais).

---

## 6. Questions fréquentes

**J'ai oublié l'adresse du panel.**
L'adresse contient le code d'accès (`/<code>/login`). Demandez au Propriétaire
de votre panel. Les codes se trouvent sous **Paramètres › Général**, dans la
carte **Codes d'accès** ; seul le Propriétaire peut les modifier.

**La connexion affiche « Nom d'utilisateur ou mot de passe invalide. », alors
que tout est correct.**
Vérifiez que vous êtes sur le bon panel : les comptes de l'équipe uniquement sur
le panel d'administration, les revendeurs uniquement sur le panel revendeur. Le
message ne distingue volontairement pas les deux.

**« Mot de passe oublié ? » n'apparaît pas sur la page de connexion.**
L'envoi d'e-mails n'est pas configuré. Une personne autorisée à modifier les
paramètres le configure sous **Paramètres › E-mail**. Le lien apparaît ensuite.

**J'ai perdu le téléphone avec mon application d'authentification.**
Connectez-vous avec un code de récupération ou une clé d'accès. Si vous n'avez
ni l'un ni l'autre, le Propriétaire peut choisir **Réinitialiser la 2FA** pour
votre compte sous **Paramètres › Équipe**.

**Une entrée de menu de ce manuel me manque.**
Votre rôle ou vos permissions ne la couvrent pas, le domaine ne fait pas partie
de votre formule ou (dans le panel revendeur) votre groupe de revendeurs ne la
permet pas.
