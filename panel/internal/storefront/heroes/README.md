# Storefront demo pictures

The pictures a storefront can show before its owner uploads any
(`heroes.go`: the set, the purpose of each, which theme each hero suits,
the pick by storefront id). Every picture has a **purpose**:

| purpose    | pictures                                                    | for                                   |
|------------|-------------------------------------------------------------|---------------------------------------|
| `hero`     | ember, velvet, aurora, floodlight, velocity, volt, morning, paper, blocks, pop, slate, dusk | the hero; each theme has its own few  |
| `features` | feat-channels, feat-quality, feat-everywhere, feat-support, feat-payment, feat-catchup | many channels, picture quality, works everywhere, support, secure payment, catch-up |
| `devices`  | device-tv, device-mobile, device-box, device-laptop         | a TV, a tablet and a phone, a set-top box, a laptop |
| `app`      | app-player, app-channels, app-guide, app-home                | screens of a made-up player app       |

`DemoHeroes()` are the hero pictures, `DemoPictures(purpose)` the ones of a
purpose (all of them, heroes first, for `""`).

The section pictures are shown as a 21:9 band and as a 4:3 tile, so what
matters in them sits in the middle (x 200–1400, y 110–790 of 1600×900).
There is no writing in them, so they suit a shop in any language: text is
drawn as bars, and the channels of the made-up app have plain shapes for
logos and no names.

- **Made in-house, free of any licence.** Every picture is a drawing
  (gradients, soft shapes, lines, plain devices and screens) written as SVG in
  `ui/scripts/storefront-art.mjs`. No stock photo, no third-party
  artwork, no font and no real channel, brand or person is in them, so they
  can ship with the panel and be used by every storefront without credit.
- 1600×900, each as WebP and as JPEG, each under 300 KB (the script refuses
  a bigger one).

## Changing them

Edit the drawing in `storefront-art.mjs` (the `designs` list, the section
pictures at its end; a new one also needs an entry in `demoHeroes` in
`heroes.go` with its purpose, and a new hero one in a theme's kit), then
draw them all again, or only the ones named:

```sh
cd ui
CHROME_PATH=/path/to/chrome node scripts/storefront-art.mjs heroes
CHROME_PATH=/path/to/chrome node scripts/storefront-art.mjs heroes feat-quality app-guide
```

Naming the changed ones keeps the others' files as they are (another Chrome
encodes the same picture to other bytes). Commit the images with the change.

## Theme picker thumbnails

The thumbnails of the theme picker (`../site/assets/thumbs/<theme>.webp`)
are screenshots of the real home page of every theme with its sample content
and its first demo picture. Take them again whenever a theme, its sample page
or the set changes:

```sh
cd ui
CHROME_PATH=/path/to/chrome node scripts/storefront-art.mjs thumbs
```

It runs `go test -run TestThemeThumbPages ./internal/storefront/site/` to
write the pages, so Go has to be on the PATH.
