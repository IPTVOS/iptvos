-- Content language of a movie / series category (#516): the TMDB language its
-- titles get their metadata in ("DE Movies" → de-DE, "TR Filmler" → tr-TR).
-- '' = the library's language. Existing categories take it from the language
-- tag at the start of their name, as vodparse.GroupLanguage reads it.
ALTER TABLE categories ADD COLUMN content_language TEXT NOT NULL DEFAULT '';

UPDATE categories c SET content_language = m.lang
  FROM (VALUES ('DE', 'de-DE'), ('GER', 'de-DE'), ('DEU', 'de-DE'), ('AT', 'de-DE'),
               ('EN', 'en-US'), ('ENG', 'en-US'), ('UK', 'en-US'), ('GB', 'en-US'), ('US', 'en-US'), ('USA', 'en-US'),
               ('TR', 'tr-TR'), ('TUR', 'tr-TR'),
               ('FR', 'fr-FR'), ('FRA', 'fr-FR'), ('FRE', 'fr-FR'),
               ('ES', 'es-ES'), ('ESP', 'es-ES'), ('SPA', 'es-ES'),
               ('IT', 'it-IT'), ('ITA', 'it-IT'),
               ('NL', 'nl-NL'), ('NLD', 'nl-NL'), ('DUT', 'nl-NL'),
               ('PL', 'pl-PL'), ('POL', 'pl-PL'),
               ('PT', 'pt-PT'), ('POR', 'pt-PT'),
               ('AR', 'ar-SA'), ('ARA', 'ar-SA'), ('ARB', 'ar-SA')) AS m (tag, lang)
 WHERE c.category_type IN ('vod', 'series')
   AND substring(c.name from '^\s*[\[|(]?\s*([A-Z]{2,3})\s*[\]|)]?(?:\s*[-:|]\s*|\s+)\S') = m.tag;
