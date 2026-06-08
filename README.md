# VibeScore

Indexe une collection de fichiers Guitar Pro (`.gpx` / `.gp`), permet de la
rechercher (titre, artiste, album, tempo, signature, **tonalité**) et d'afficher
chaque morceau sous forme de partition simplifiée : diagrammes d'accords, grille
de mesures et accords alignés au-dessus des paroles, le tout coloré par degré.

- **Backend** : Go + [Echo](https://echo.labstack.com/), stockage **SQLite**
  (pur Go via `modernc.org/sqlite`, sans cgo → binaire unique).
- **Conversion** : décodage des conteneurs Guitar Pro (BCFZ / BCFS / zip / gpif
  brut) et parsing GPIF **100 % en Go**.
- **Frontend** : Vue 3 + Vite, embarqué dans le binaire (`go:embed`).

## Fonctionnalités

- **Recherche** par titre/artiste/album/tempo/signature/tonalité, facettes,
  tri, pagination, onglet « Mes morceaux » (favoris).
- **Détection de tonalité** déduite des accords joués (couverture diatonique :
  gère les vamps IV–V et les tonalités mineures), pas la signature notée du
  fichier (souvent laissée à 0).
- **Vue morceau** :
  - gamme I→VII de la tonalité avec doigtés (depuis le fichier ou la
    bibliothèque intégrée pour les accords absents) ;
  - accords du morceau annotés du **degré** (chiffrage romain), triés par degré ;
  - couleurs **par degré** (variables CSS, s'adaptent au thème) ;
  - grille de mesures : `%` pour un accord répété, glyphe de pause `𝄽` pour une
    mesure sans accord, survol = diagramme ;
  - accords au-dessus des paroles **strictement alignés sur les changements de
    la grille** (même nombre, même ordre, par section).
- **Par morceau, sans modifier le `.gpx`** (tables overlay en base) :
  favori (★), annotations par mesure (texte + diagramme custom), override de
  doigté d'accord, **transposition** d'affichage (±11 demi-tons), **note
  markdown**.
- **Thème** clair / sombre (clair = tons papier peu agressifs), persisté.
- **Réindexation** et **vidage de cache** depuis l'interface.

## Architecture

```
cmd/indexer      CLI : scanne un dossier et (ré)indexe les métadonnées dans SQLite
cmd/server       serveur Echo : API REST + SPA embarquée
internal/gpx     décodage conteneur + parsing GPIF + détection de tonalité
internal/store   schéma SQLite, recherche, facettes, cache JSON, overlays
internal/index   walk concurrent + upsert incrémental
internal/api     handlers HTTP (Echo)
web/             application Vue (build → web/dist, embarqué)
  src/music.js     théorie : degrés, transposition, gamme diatonique
  src/chordlib.js  doigtés standards + transposition d'un morceau
testdata/        fixtures + snapshots JSON pour les golden tests
```

### Extensibilité des formats

Le pipeline est `fichier → ReadGPIF (conteneur) → Select(doc) → Parser`. Pour
ajouter un format, implémentez `gpx.Parser` (`CanParse`, `ParseMetadata`,
`ParseSong`) et appelez `gpx.Register(...)` dans un `init()`. Le format actuel
(GP6/GP7 `score.gpif`) est dans `internal/gpx/gpif.go`.

## Démarrage rapide

```sh
# 1. Construire le frontend (embarqué dans le binaire serveur)
make web

# 2. Indexer la collection (incrémental aux runs suivants)
make index ROOT=~/nas.lan/guitare/GuitarPro DB=vibescore.db

# 3. Lancer le serveur (API + interface) sur http://localhost:8080
make serve ROOT=~/nas.lan/guitare/GuitarPro DB=vibescore.db
```

> Le serveur a besoin de `--root` : la base ne stocke qu'un chemin **relatif**,
> le chemin absolu est reconstruit à partir de `--root` (base portable).

### Cibles make utiles

```sh
make all          # build front + binaires (vide aussi le cache JSON)
make build        # binaires Go dans ./bin (+ clear-cache)
make clear-cache  # vide le cache JSON des morceaux (re-parse au prochain affichage)
make test         # golden tests
```

### Développement frontend

```sh
make dev                 # terminal 1 : API Go avec CORS permissif (:8080)
cd web && npm run dev    # terminal 2 : Vite (proxy /api → :8080)
```

## API

| Méthode | Route | Description |
|--------|-------|-------------|
| `GET`  | `/api/songs` | Recherche paginée : `q`, `artist`, `album`, `tempo_min`, `tempo_max`, `sig`, `key`, `starred`, `sort` (`title\|artist\|album\|tempo\|bars`, suffixe ` desc`), `limit`, `offset`/`page`. |
| `GET`  | `/api/songs/:id` | JSON complet du morceau (converti à la demande, mis en cache) + `starred`, `transpose`, `note`, `chord_overrides`. |
| `GET`  | `/api/facets` | Valeurs des filtres (artistes, signatures, tonalités, plage de tempo). |
| `POST` | `/api/songs/:id/star` | `{ "starred": bool }`. |
| `POST` | `/api/songs/:id/transpose` | `{ "semitones": int }` (±11). |
| `POST` | `/api/songs/:id/note` | `{ "note": string }` (markdown). |
| `GET` `PUT` `DELETE` | `/api/songs/:id/annotations[/:bar]` | Annotations par mesure (texte + diagramme). |
| `PUT` `DELETE` | `/api/songs/:id/chords/:name` | Override de doigté d'un accord. |
| `POST` | `/api/reindex` | Scan en tâche de fond (`?full=true` = tout réindexer + vide le cache). |
| `GET`  | `/api/reindex/status` | Progression du scan. |
| `POST` | `/api/clearcache` | Vide le cache JSON sans réindexer. |

## Notes

- **Artiste / titre** : si le GPIF n'a pas les tags, l'indexeur les déduit du
  nom de fichier (`artiste_titre-official-<id>`) puis, à défaut, du dossier
  parent. Le motif historique « Artiste - Titre » est aussi géré.
- **Cache** : le JSON complet est mis en cache en base, invalidé si le fichier
  change (mtime). Après une modif du **code de conversion**, le fichier n'ayant
  pas changé, videz le cache (`make clear-cache`, bouton « Clear cache », ou
  `--full`) pour voir le nouveau rendu.
- **État par morceau** (favori, annotations, overrides, transpose, note) survit
  à la réindexation : tables séparées / colonnes jamais touchées par l'upsert.
  La base migre automatiquement à l'ouverture (ajout de colonnes, suppression
  de l'ancienne colonne `path` en préservant les ids).
- **Tests** : `make test` compare la sortie Go à des snapshots de référence
  (`testdata/*.json`). Ces snapshots reflètent désormais la sortie **du port
  Go** (la parité octet-à-octet avec le POC Python d'origine a été abandonnée au
  profit de la détection de tonalité et du placement d'accords).

```sh
go test ./...
```
