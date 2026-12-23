# Fonts of the storefront themes

The storefront pages serve their fonts from the panel (no request to a third
party). The files are the `latin` and `latin-ext` subsets as packaged by
[Fontsource](https://fontsource.org), unchanged. All five families are
licensed under the SIL Open Font License, Version 1.1
(https://openfontlicense.org), which allows bundling and redistribution with
software; the fonts are not sold on their own and keep their names.

| Family | Files | Package | Copyright |
|---|---|---|---|
| Inter (variable, 100–900) | `inter-*-wght-normal.woff2` | `@fontsource-variable/inter` 5.3.0 | Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter) |
| Archivo (variable, 100–900) | `archivo-*-wght-normal.woff2` | `@fontsource-variable/archivo` 5.3.0 | Copyright 2020 The Archivo Project Authors (https://github.com/Omnibus-Type/Archivo) |
| Oswald (variable, 200–700) | `oswald-*-wght-normal.woff2` | `@fontsource-variable/oswald` 5.3.0 | Copyright 2016 The Oswald Project Authors (https://github.com/googlefonts/OswaldFont) |
| Source Serif 4 (variable, 200–900, upright and italic) | `source-serif-4-*-wght-{normal,italic}.woff2` | `@fontsource-variable/source-serif-4` 5.3.1 | Source Serif by Adobe (https://github.com/adobe-fonts/source-serif); the package's LICENSE names "Google Inc." as the holder of the notice |
| Barlow Condensed (600, 700, 700 italic) | `barlow-condensed-*-{600,700}-*.woff2` | `@fontsource/barlow-condensed` 5.3.0 | Copyright 2017 The Barlow Project Authors (https://github.com/jpt/barlow) |

To update: install the packages above with npm in a temporary directory and
copy the listed files from each package's `files/` folder.
