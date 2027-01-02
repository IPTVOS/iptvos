/** Content languages: the TMDB language of a library's or a category's metadata.
 *  The same list as the server's (vodparse.Languages). */
export const LANGUAGES = [
  ['de-DE', 'Deutsch'], ['en-US', 'English'], ['tr-TR', 'Türkçe'], ['fr-FR', 'Français'], ['es-ES', 'Español'], ['it-IT', 'Italiano'],
  ['nl-NL', 'Nederlands'], ['pl-PL', 'Polski'], ['pt-PT', 'Português'], ['ar-SA', 'العربية'],
  ['pt-BR', 'Português (Brasil)'], ['es-MX', 'Español (México)'], ['fr-CA', 'Français (Canada)'],
] as const;

/** Guide languages: what Settings offers to keep an XMLTV guide's titles and descriptions in (two letters, as guides name them). */
export const GUIDE_LANGUAGES = [
  ['de', 'Deutsch'], ['en', 'English'], ['tr', 'Türkçe'], ['fr', 'Français'], ['es', 'Español'], ['it', 'Italiano'], ['nl', 'Nederlands'],
  ['pl', 'Polski'], ['pt', 'Português'], ['ar', 'العربية'], ['ru', 'Русский'], ['uk', 'Українська'], ['el', 'Ελληνικά'], ['sv', 'Svenska'],
  ['da', 'Dansk'], ['no', 'Norsk'], ['fi', 'Suomi'], ['cs', 'Čeština'], ['sk', 'Slovenčina'], ['hu', 'Magyar'], ['ro', 'Română'],
  ['bg', 'Български'], ['hr', 'Hrvatski'], ['sr', 'Srpski'], ['sq', 'Shqip'], ['he', 'עברית'], ['fa', 'فارسی'], ['hi', 'हिन्दी'],
] as const;

export const guideLanguageName = (code: string) => GUIDE_LANGUAGES.find(([c]) => c === code)?.[1] ?? code.toUpperCase();

/** The guide languages the panel keeps (the setting epg_languages, "de,en"). */
export const keptGuideLanguages = (setting?: string) => (setting ?? '').split(',').filter(Boolean);
