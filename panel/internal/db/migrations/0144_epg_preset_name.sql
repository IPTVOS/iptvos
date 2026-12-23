-- The panel's ready-made per-country guides are called "IPTV OS EPG" (owner's decision, 8 Dec 2026).
-- Sources added from the list before carry the old automatic name "epgshare01 · <country>": rename those.
-- A name the customer changed, and every address, stay as they are.
UPDATE epg_sources
   SET name = 'IPTV OS EPG · ' || substr(name, length('epgshare01 · ') + 1)
 WHERE url LIKE 'https://epgshare01.online/%'
   AND name LIKE 'epgshare01 · %';
