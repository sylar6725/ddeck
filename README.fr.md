# ddeck — clonage de disques avec `dd`, en TUI

🇬🇧 [English version](README.md)

ddeck est une interface texte (Linux) pour `dd` :

![ddeck avec deux copies en cours : cadres source et destination en haut, copies avec progression, vitesse et ETA en bas](screenshot/copy-running.png)

L'interface est en anglais par défaut. Appuyez sur `l` (ou `F2`) à tout moment pour passer en français, et inversement.

## Pourquoi ddeck plutôt que `dd` seul ?

`dd` est puissant mais impitoyable : une faute de frappe dans `of=` et c'est le mauvais disque qui est effacé, sans avertissement. ddeck garde la puissance de `dd` et ajoute la sécurité et le confort qui lui manquent.

- **Aucun chemin de périphérique à taper** : on choisit les disques dans une liste qui affiche le modèle, la taille, le type (NVMe, SSD, HDD, USB, SD) et le numéro de série. Fini les confusions entre `/dev/sdb` et `/dev/sdc`.
- **Protection contre l'erreur classique** : l'inversion source / destination. ddeck examine le contenu réel des deux disques. Si la source paraît vide, ou si la destination contient des données, il faut taper un mot de confirmation.
- **Les copies dangereuses sont tout simplement impossibles** : le disque système, un disque monté ou un disque trop petit ne peuvent jamais être choisis comme destination.
- **De bons réglages sans être expert** : la taille de bloc et les options sont choisies selon le matériel. Les copies vont plus vite qu'avec le bloc de 512 octets par défaut de `dd`, et les données sont réellement écrites sur le disque (`conv=fsync`) avant que ddeck annonce « terminée ».
- **Une vraie progression** : pourcentage, vitesse, temps restant (ETA) et durée écoulée, au lieu du simple compteur d'octets de `dd`. Grâce à `oflag=direct`, la progression montre ce qui est réellement écrit, pas ce qui attend dans le cache.
- **Plusieurs clonages en même temps** : on lance une copie, puis une autre aussitôt, et on les suit toutes dans la même fenêtre. Les disques déjà utilisés ne peuvent pas être choisis deux fois.
- **Copies vérifiées** : à la demande, ddeck relit les deux côtés une fois la copie finie et confirme qu'ils sont identiques, ou montre où ils diffèrent.
- **Images disque** : sauvegarder un disque dans un fichier `.img` (compressé avec zstd si on veut) et le restaurer plus tard, avec à côté un fichier texte qui décrit le disque d'origine.
- **Les secteurs défectueux n'arrêtent pas la copie** : les blocs illisibles sont remplis de zéros, comptés et signalés, au lieu que `dd` abandonne en cours de route.
- **Les longues copies sont protégées** : l'ordinateur ne peut pas se mettre en veille pendant une copie, un bip et une notification bureau signalent la fin, et ddeck peut éteindre l'ordinateur une fois toutes les copies terminées (`p`). Lancé avec `--screen`, il continue les copies même si le terminal ou la connexion SSH se ferme.
- **Annulation propre** : on annule une copie (`x`) sans arrêter les autres. Quitter pendant des copies demande d'abord une confirmation.
- **Transparent** : la commande `dd` exacte est affichée avant chaque copie. On sait ce qui va tourner, et on peut la réutiliser dans un script.
- **Facile à déployer** : un seul binaire statique, sans dépendances. La machine cible n'a besoin que de `lsblk` et `dd`, présents sur presque tous les Linux. Sans root, ddeck fonctionne quand même en lecture seule pour examiner les disques.
- **Anglais ou français** : on change de langue à tout moment avec `l`.

## Ce que fait l'application

- **Les 3 cadres** : la source en haut à gauche, la destination en haut à droite (sans le disque source), les copies en bas. Chaque copie occupe 3 lignes : les disques, la barre de progression, puis volume copié, vitesse, ETA, durée écoulée et options utilisées.
- **Détection** de tous les disques via `lsblk` : SATA, NVMe, USB, SD/MMC et loop. Les snaps et le zram sont ignorés.
- **Protection contre l'inversion** : à la confirmation, ddeck relit les deux disques. Il cherche une table de partitions, des systèmes de fichiers, et lit des échantillons au début, au milieu et à la fin du disque. Si la source paraît vide, ou si la destination n'est pas vide, il faut taper `OUI` (ou `YES` en anglais) pour forcer.
- **Blocages sans possibilité de forcer** : lancement sans root, destination montée, destination trop petite, ou destination qui est le disque système.
- **Options de `dd` adaptées au matériel** : c'est le disque le plus lent qui fixe la taille de bloc (voir le tableau ci-dessous).
- **Plusieurs copies en même temps** : une fois une copie lancée, on revient au choix de la source. Les disques déjà pris par une copie ne sont plus sélectionnables.
- **Vérification** : `v` dans l'écran de confirmation pour vérifier après la copie, ou `v` sur une copie du cadre Copies : pendant la copie, la vérification est programmée ; une fois la copie finie, elle est lancée tout de suite. La vérification relit les deux côtés : elle dure à peu près autant que la copie.
- **Mise en veille bloquée** pendant les copies et les vérifications (via `systemd-inhibit`, s'il est présent).
- **Extinction à la fin** : `p` (en root) et l'ordinateur s'éteint une fois toutes les copies et vérifications terminées. L'en-tête indique ce qui va se passer : `⏻ restera allumé à la fin` ou `⏻ s'éteindra à la fin`. Quand la dernière copie se termine, un compte à rebours d'une minute s'affiche dans l'en-tête ; `p` l'annule, et une vérification lancée entre-temps le repousse. ddeck quitte ensuite, démonte ce qu'il a monté, puis lance `systemctl poweroff`.
- **Signal de fin** : un bip du terminal et une notification bureau (`notify-send`, affichée dans la session de l'utilisateur qui a lancé `sudo`). Sans bureau, par exemple en SSH, il reste le bip.

## Déroulement

Les captures ci-dessous sont en anglais, la langue par défaut ; la touche `l` passe l'interface en français, comme sur la capture du haut.

1. **Source** (cadre en haut à gauche) : choisir le disque à copier.
2. **Destination** (cadre en haut à droite) : choisir le disque à écraser. Le disque système, les disques trop petits et ceux déjà pris par une copie ne sont pas sélectionnables.

   ![Liste des destinations : le disque système et les disques trop petits sont marqués en rouge et ne peuvent pas être choisis](screenshot/destination-blocked.png)

   Les disques qui contiennent déjà des données sont signalés par ⚠ : on voit le risque avant de choisir.

   ![Liste des destinations : les disques qui contiennent des données sont signalés](screenshot/destination-contains-data.png)

3. **Confirmation** : récapitulatif des deux disques, des vérifications et de la commande `dd` retenue. `O` pour lancer (`Y` en anglais).

   ![Confirmation : toutes les vérifications sont au vert, la commande dd exacte est affichée](screenshot/confirm-copy.png)

   Les points mineurs apparaissent en jaune sans bloquer la copie, par exemple une source montée :

   ![Confirmation avec un avertissement : la source est montée](screenshot/confirm-source-mounted.png)

   Si la source paraît vide ou si la destination contient des données, ddeck soupçonne une inversion et demande de taper `OUI` + Entrée (`YES` en anglais) :

   ![Alerte d'inversion : la source paraît vide et la destination contient des données, il faut taper le mot de confirmation](screenshot/swap-warning.png)

4. **Copies** (cadre du bas) : suivi de la copie. On peut aussitôt en lancer une autre ; elle s'ajoute en dessous.

   ![Une copie en cours, avec progression, vitesse, ETA et durée écoulée](screenshot/two-copies-fr.png)

## Images disque

La dernière ligne de chaque liste ouvre le navigateur d'images, en deux étapes :

1. **Où ?** Chaque disque est listé avec ses partitions en dessous : les partitions montées avec leur point de montage et leur espace libre, les non montées que ddeck monte dans `/mnt/ddeck/` quand on les choisit, et celles qu'il ne peut pas utiliser (swap, LUKS, LVM…) en gris avec la raison. Le disque sauvegardé n'est jamais proposé. Le dossier personnel et `/` sont en bas.
2. **Quel dossier ?** Seuls les dossiers (et, pour une restauration, les fichiers `.img` / `.img.zst`) sont listés ; les dossiers système comme `/proc` ou `lost+found` sont masqués. Échap revient à la liste des disques.

- **Destination → 📄 Sauvegarder dans une image…** : on choisit une partition, un dossier (`N` en crée un nouveau), puis **[ Enregistrer ici ]** ou `S`. ddeck démonte tout seul ce qu'il a monté à la fin de la copie (et en quittant). Les disques vides sont listés aussi (aucune partition, que des zéros là où ddeck a regardé) : Entrée, puis O, et ddeck crée une table GPT avec une partition ext4 sur tout le disque (étiquette `ddeck`, nécessite `sfdisk` et `mkfs.ext4`), la monte et l'ouvre.
- **Nom de l'image** : `dd-<modèle>-<AAAAMMJJ>.img`, `dd-<source>-<AAAAMMJJ>.img` (le nom du périphérique, par ex. `dd-sda-20261129.img`), ou un nom personnalisé.
- **Compression** : ddeck demande s'il faut compresser avec zstd (`.img.zst`). L'espace vide ne prend presque rien une fois compressé. Si zstd n'est pas installé, l'image n'est pas compressée.
- **Fichier d'info** : à côté de l'image, `<image>.txt` décrit le disque d'origine : modèle, numéro de série, taille, secteurs, table de partitions et partitions (`lsblk`), commande `dd`, compression, erreurs de lecture, et l'empreinte SHA-256 des données du disque (calculée pendant la copie, sans relire l'image). Si la sauvegarde échoue ou est annulée, il est marqué `INCOMPLETE`.
- **Source → 📄 Restaurer depuis une image…** : on choisit un fichier `.img` ou `.img.zst` (ici, les partitions sont montées en lecture seule). Sous la liste, un aperçu montre ce que dit le fichier d'info de l'image sélectionnée : disque d'origine, taille, date, complète ou non. La confirmation affiche ce que dit le fichier d'info sur le disque d'origine, et demande de taper `OUI` si l'image est marquée incomplète ou si la destination contient des données.

Vérifications pour une sauvegarde : l'image ne peut pas être écrite sur le disque sauvegardé, il faut assez d'espace libre (pour une image compressée, ddeck avertit seulement), et écraser un fichier existant demande `OUI`.

## Secteurs défectueux

ddeck lance `dd` avec `conv=noerror,sync` : quand un bloc est illisible, `dd` continue et écrit des zéros à sa place. La copie se termine par `⚠ Terminée, N erreurs de lecture`, et le fichier d'info d'une image note ce nombre.

Le compromis : `dd` remplace le bloc entier, donc un seul secteur illisible peut mettre à zéro jusqu'à `bs` octets (4 Mo pour un disque dur). Une vérification après une telle copie signalera une différence, ce qui est normal. Pour un disque qui lâche, préférez [`ddrescue`](https://www.gnu.org/software/ddrescue/), qui réessaie et cerne les zones abîmées.

Quand la taille du disque n'est pas un multiple de `bs`, ddeck copie d'abord les blocs complets, puis la fin du disque secteur par secteur : le remplissage par des zéros ne déborde jamais au-delà de la fin d'une destination de même taille.

## Options dd selon le matériel

| Le plus lent | bs  | Lecture directe |
|--------------|-----|-----------------|
| NVMe         | 16M | oui (si les deux disques sont SSD/NVMe) |
| SSD SATA     | 8M  | oui (si les deux disques sont SSD/NVMe) |
| HDD/USB/SD   | 4M  | non             |

Options toujours présentes : `iflag=fullblock conv=noerror,sync status=progress`, plus `oflag=direct conv=fsync` quand on écrit sur un disque. Pour une image, `dd` lit le disque et ddeck écrit le fichier (via `zstd` si elle est compressée) ; pour une restauration, `dd` lit le fichier (via `zstd -dc` si elle est compressée).

## Installation

Il faut Go ≥ 1.22. Depuis Windows, macOS ou Linux :

```
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o ddeck .
```

La version affichée à côté du titre est `dev` pour une telle compilation ; ajoutez `-X ddeck/internal/version.Version=v1.1.0` à `-ldflags` pour la fixer (les binaires des Releases l'ont).

On obtient un binaire statique sans dépendances. Il faut juste `lsblk` et GNU `dd` sur la machine cible. Sur les Ubuntu qui fournissent la réécriture en Rust des coreutils (uutils) comme `dd`, ddeck utilise `gnudd` (paquet `gnu-coreutils`) ; sans GNU `dd`, il refuse de copier, car le `dd` uutils a produit une copie fausse en annonçant un succès. En option : `zstd` (images compressées), `systemd-inhibit` (blocage de la veille), `notify-send` (notifications), `screen` (`--screen`).

Des binaires prêts à l'emploi sont sur la page [Releases](https://github.com/sylar6725/ddeck/releases).

```
sudo ./ddeck
sudo ./ddeck --screen    # dans une session GNU screen nommée « ddeck »
```

Avec `--screen`, ddeck tourne dans une session `screen` : les copies continuent si le terminal ou la connexion SSH se ferme. On se détache avec `Ctrl+A` puis `D` ; `sudo ./ddeck --screen` (ou `sudo screen -r ddeck`) y revient. Quitter ddeck ferme la session. `--version` affiche la version.

## Touches

| Touche  | Action |
|---------|--------|
| ↑/↓ j/k | naviguer |
| Entrée  | valider |
| Échap   | étape précédente |
| Tab     | aller dans le cadre Copies et en revenir |
| v       | confirmation : vérifier après la copie · cadre Copies : vérifier (ou programmer la vérification d'une copie en cours) |
| x       | annuler la copie ou la vérification sélectionnée (cadre Copies) |
| d       | retirer une copie terminée de la liste |
| r       | relancer la détection des disques |
| p       | éteindre l'ordinateur une fois toutes les copies terminées (appuyer à nouveau pour annuler) |
| l / F2  | changer de langue anglais ⇄ français (`F2` marche aussi pendant la saisie de `OUI`) |
| q       | quitter (confirmation demandée si des copies tournent) |

Dans le navigateur d'images : Entrée ouvre une partition (en la montant si besoin), un dossier, ou choisit un fichier ; `u` démonte une partition montée par ddeck ; ← ou Retour arrière remonte au dossier parent ; `S` enregistre ici et `N` crée un dossier (sauvegarde) ; Échap revient d'une étape.

## Tester sans risque (loop devices)

```
truncate -s 512M src.img dst.img
sudo losetup -fP --show src.img     # → /dev/loopX
sudo losetup -fP --show dst.img     # → /dev/loopY
printf 'label: gpt\n,,L\n' | sudo sfdisk /dev/loopX
sudo mkfs.ext4 /dev/loopXp1
sudo ./ddeck                        # loopX → loopY
cmp src.img dst.img && echo identiques
```

## Licence

[MIT](LICENSE)

## Développement

```
go vet ./... && go test ./...
```

Les tests de bout en bout sur de vrais périphériques bloc (loop devices, taille de disque qui n'est pas un multiple de `bs`, secteurs défectueux simulés avec `dmsetup`, partitionnement d'un disque vide) demandent les droits root :

```
go test -tags e2e -c -o dde2e.test ./internal/dd/ && sudo ./dde2e.test -test.v
go test -tags e2e -c -o diske2e.test ./internal/disk/ && sudo ./diske2e.test -test.v
```

GitHub Actions les lance tous à chaque push, et compile le binaire de la Release à chaque tag `v*`.

- [internal/disk/](internal/disk/) : détection (`lsblk`) et inspection du contenu
- [internal/dd/](internal/dd/) : choix des options et exécution de `dd`
- [internal/ui/](internal/ui/) : interface Bubble Tea
- [internal/i18n/](internal/i18n/) : langue courante (anglais/français)
- [internal/power/](internal/power/) : blocage de la mise en veille pendant les copies, extinction à la fin
