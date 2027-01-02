# Changelog

## [Unreleased]

### Added
- **A title in several categories:** a movie or series can be placed in more than one category by hand, one of them its **Primary category** (**Categories in the apps** on the title's page, **Assign titles** on a category). Apps that know one category per title, and playlists, get the primary one; `category_ids` names all of them, every category lists its titles, and "all" names a title once. **Category…** for a selection of titles can add to a category, remove from it, replace the categories or set the primary one. What you had stays as the primary category. When somebody else changed a title's categories while its page was open, saving says so and changes nothing. Admin API: `PUT /api/admin/vod/items/{id}/categories` (`category_ids`, `main_id`; with `from_ids` only if these are still its categories), `mode` for the bulk action `category`; adding titles to a category (`PUT /api/admin/categories/{id}/titles`) no longer takes them out of their other one.
- **Series numbered through** (`Show E137`, stored as season 1): when TMDB keeps the series in several seasons, each episode gets the details of the episode at that place, by TMDB's absolute order of the series or, without one, by its seasons as aired. A series kept in seasons is not touched. The requests count against the TMDB limit you set.
- **IMDb and TVDB ids in file names** (`{imdb-tt…}`, `{tvdb-…}`) now also find the title for series files on the stream servers, and a TVDB id for a movie; they are looked up at TMDB, as before.
- **Watch Folders:** a folder can put its new titles into several **Categories**, the first one their primary category; all of them are kept in the folder's bouquets. Admin API: `category_ids` on a Watch Folder (`category_id` is the first of them).
- **Pick from a provider** (above **Movies** and **Series**): search the playlists your providers have loaded by name and year, over one provider or all, see cover, quality, language and what is in the library already, tick several and add them to a category and library the way an import does; a series comes with all its episodes. Nothing is downloaded for the search. Admin API: `GET` and `POST /api/admin/titles/pick`.
- **Age ratings:** movies and series get the age rating of one country with their details from TMDB (**Settings › General › Country of the age ratings**; the next best country where that one has not rated the title), kept as an age and as the rating with its country. **Age rating** in **Edit details…** sets it by hand and then stays. Title pages in the panel, the web player and the portal show it; the player API carries `age` and `age_rating`, and `mpaa_rating` for movies. It applies to titles whose details are loaded from now on.
- **Age lock for a line** (**Ask for the PIN from age** in the line's form, **Age lock** in the customer area; off unless you set it): the web player and the portal for set-top boxes hide movies and series rated at that age or above, also as another version and in the search, until the line's PIN is entered (**Unlock titles**, the yellow key in the portal); boxes and apps on the portal protocol ask for the parental PIN of the box. **Also titles without an age rating** is its own switch. Playlists and apps that sign in with the line's login cannot ask for a PIN: **Leave these titles out where no PIN can be asked** takes the titles out of their lists (a link saved before still plays). The lock needs a PIN. Admin API: `age_pin`, `age_unrated`, `age_leave_out` on a line; player API: `age_lock` on a title and `age_pin` in `user_info`, `locks=1` from a player that asks for the PIN itself.
- **Commands to a set-top box** (**Set-top box…** on a line, next to its box and for a selection of lines): besides the message on the screen, **Reload the portal**, **Restart the box** and **Open a channel**, each with what became of it (**Waiting**, **Sent**, **Confirmed**, **Not online**, **Too old**, **Channel gone**, **Withdrawn**). A command waits 15 minutes and is handed out once; one waits per line, the same kind comes again only after a pause (restart 10 minutes, reload 2 minutes, channel 10 seconds), and a waiting one can be withdrawn. For many lines the boxes take it in turns, and the whole action can be taken back. Resellers can use it for their own lines. Restart needs a MAG-compatible box; apps in protocol mode may ignore commands.
- **Portal for set-top boxes:** **Search** over channels, movies and series with a keyboard for the remote, **Settings** kept per box (language, preferred audio and subtitles, large channel list, clock, time zone, picture, the PIN for locked content), and the audio track, subtitles and picture while something plays (blue key). A movie that is there in several languages has a **Language** row on its page and behind the blue key; changing it goes on at the same position.
- **Watch Folders in the panel** (**Library › Libraries**, card **Watch Folders**): add, change, switch off and remove the directories a stream server scans for new movies and series, each with its library and, if you like, a category, bouquets and a language for the new titles. **Scan now**, a **Dry run** that lists what would be imported and under which title, and the last result with what was skipped and why. A server accepts only directories below those its own config allows (`watch_roots`), follows no links out of them and only reads; removing a folder deletes no file and no title. A folder whose drive is not mounted is reported as such and changes nothing in the library. A new folder is scanned at once; a large one is taken in passes of 500 files, so viewers keep the disk. Folders from a server's config file go on working and can be taken over. Staff need the **Movies & series** right. **Update your stream servers** for this.
- **Own encoder** (**Source type** in the channel editor): send a channel yourself from OBS, a hardware encoder or FFmpeg to its stream server, over SRT (with encryption, if you like) or RTMP. The card **Own encoder** shows the address, the channel's key with **New key**, whether the server is **Receiving** with codec, resolution and bit rate, and the last refused attempt. Backup sources play while the encoder does not send, and the channel returns to it by itself. The stream servers use the ports 8890/udp and 1935/tcp for it, which no install and no update opens: `sudo iptvos firewall encoders on` on the server the encoder sends to. **Update agent** first (**Servers**). The key and the card go with the **Channels** right. Settings for OBS and FFmpeg are in the manual, chapter **Own encoder**.
- **Your own channel logos:** **Choose or upload a logo** in the channel editor and for custom channels takes a PNG or JPEG. The panel makes large pictures smaller and serves them from your server.
- **Prometheus:** `GET /api/admin/engine/metrics` gives the state and load of all stream servers and the running channels, read with an API key. The stream servers open no port for it.
- **Renewal reminders in several steps:** besides the first e-mail, **And again** sends further ones 7, 3 or 1 day before the expiry. Reminders sent before the update count, so nobody gets one twice.
- **Webhook `line.expiring`:** sent 7, 3 and 1 day before a line expires, with `days_left`, also for your resellers' own lines; not in the first half of a line's time. Webhooks without chosen events get it too.
- **Templates** for categories and bouquets (**Templates** on both pages): ready-made ones for live channels and for movies and series, in five languages and with a prefix if you like, and your own, saved from what you have. You see the list first and untick what you do not want; what exists stays as it is.
- **Busy servers:** a warning on the server's page and the dashboard when its processor or memory is at 90 % or more and does not drop below 80 % for ten minutes. Under the charts of the last 24 hours the page says whether the server has room or what is tight.
- **Watch history of a line:** the line's **Actions** menu shows which channels, movies and episodes it watched, when and for how long. Off until you turn on **Record** under **Settings › Data & logs**; kept for 7 days unless you change it, without IP addresses and adult content.
- **Test a backup:** **Test restore** under **Maintenance › Backups** restores a backup into a separate, empty database, counts what it holds and deletes it there again, without touching your panel. Once a week by itself if you turn it on; the dashboard warns when it fails.
- **Maintenance video:** while announced maintenance runs, viewers of a channel that does not play see a short video about it (**Settings → Streaming → Status videos**).
- **Activation codes** (**Lines → Activation codes**): up to 200 lines at a time, each with its own login, whose time starts when they are first played. Until then they are **Not used yet** and get no reminders; a code not used by its last day expires. Resellers pay when they create them. Also `POST /api/admin/lines/codes`; the API and the webhooks give `start_hours` until the first use.
- **Keep a programme:** a part of a channel's catch-up recording becomes a movie or an episode of your library and stays when the recording is deleted (**Keep a programme** in the channel's **Catch-up** card). Choose the programme from the guide or a time of your own. **Update your stream servers** for this.
- **Planned recordings** (**Streams → Recordings**): record a programme that has not begun yet, chosen from the guide or by time, with minutes before and after. The channel is started and recorded for that time, also without viewers and without catch-up, and the part becomes a title of your library; afterwards the channel is what it was. If the guide moves the programme, the plan follows; times you set by hand stay fixed. A viewer's channel comes first unless you switch on **This recording keeps its connection**. **Record every episode** does it for every programme of a title on a channel, with days, a time window, **Only new episodes** and how many to keep (only what the rule records after you set that is ever deleted, and never a title you moved, renamed or edited), and shows what it takes in the next 7 days before you save. The form says beforehand what may go wrong (server away, disk, provider connections, the limit per server); the list shows coming, running, done and failed recordings, how much is missing in a title, and a failed one sends a notification. Stream servers need the agent of this version. The guide import now reads an episode's season and number and whether it is new or a repeat.
- **Send a channel to other platforms** (**Send to other platforms** in the channel editor): one of the channel's stream servers publishes it over RTMP or RTMPS, for example to YouTube, Twitch or a partner's server, up to five per channel. The picture is passed unchanged, the sound becomes AAC stereo. It starts again by itself, moves to another server when its own is gone, and **Notifications** tell you when it fails. Stream keys are stored encrypted and not shown again. **Update your stream servers** for this.
- **Fixed times in 24/7 channels:** the clock next to a title sets when it starts, daily or on some weekdays (**Streams › Custom Channels**). The other titles fill the time between; a season at 20:15 shows one episode each evening. The TV guide follows. **Update your stream servers** for this.
- **Transcoding** (**Transcoding profile** in the channel editor): the server that reads the source converts the picture to H.264 of at most 1080p, 720p or 480p and the sound to AAC stereo, for HEVC, 4K or MPEG-2 sources some players cannot play and for slow connections. It takes a lot of processor; a channel its server converts too slowly is marked. **Update your stream servers** for this.
- **Check channels nobody watches** (**Settings › Streaming › Stream health**, off): a channel that has neither played nor been checked for the time you choose is started for a few seconds on its stream server, backups included, and marked as working or not. Only while its provider keeps a connection free for a viewer. The channels that stopped working come in one message, not one each.
- **Subtitle files next to a movie:** for files already on the server (Watch Folder), the import takes `.srt` and `.vtt` files with the movie's name (`Movie.srt`, `Movie.en.srt`, `Movie.en.forced.srt`), and those in a `Subs` folder when the movie has a folder of its own, as subtitle tracks. Older files that are not UTF-8 are converted by their language. They have to be there when the movie is imported. **Update your stream servers** for this.
- **More permissions for reseller groups** (**Settings › Reseller groups**): **Require two-factor sign-in** (the account sets up an authenticator app or a passkey at its next sign-in, before anything else; API keys keep working), **See line passwords** (off: no password and no link that contains it, in the panel and the API; a password is shown once when it is set), **Change line restrictions** (countries, apps, IP addresses, ISP lock), **Credits needed for test lines** and **Fee for a sub-reseller** (charged once, shown before, booked together with the new account). An account's own value can ask for more than its group in two-factor sign-in, the credits before test lines and the fee; only your team sets less. The credits before test lines are not asked of accounts on an unlimited plan, and nothing is charged when your team creates a sub-reseller while signed in as the reseller. With **See line passwords** off, **View as customer** opens the customer area without the password and its links, and orders of new lines show their order number instead of the reference, in the panel and in webhooks. A billing system's **Open in panel** works once the account has set up its second step. Groups you have keep behaving as before. The API has the new codes `trial_min_credits`, `restrictions_off` and `maintenance_read_only`, `new_password` in the answer of a call that sets a password, and the fee in `GET /credits`.
- **Notice for a reseller group:** a plain text the group's resellers see at the top of their panel, until a date if you like, and dismissable or not.
- **Move several resellers at once:** tick them in the list and click **Move…**. Before anything moves you see for each account what goes along, which prices are deleted and which account stays where it is and why. Also `POST /api/admin/accounts/move`.
- **Reseller panel read only during maintenance:** a maintenance window can leave the reseller panel open for reading (**Reseller panel read only**, or `--reseller-read-only`). While it runs, every change of a reseller is refused, in the panel and with API keys; a mass edit it started before stops and lists what it no longer changed. Its own sign-in stays open (two-factor setup, passkeys, signing out), and customers' orders and renewals go on.
- **API: kept answers of repeated calls are stored encrypted.** The answer the panel keeps for an `Idempotency-Key` is repeated for the API key that made the call; another key of the account gets `"idempotent_replay": "other_key"` and nothing runs twice.
- **Move a reseller:** **Actions → Move** under **Resellers** puts an account below another one or at the top level, with the accounts below it, its lines and its credits. The prices set for it are deleted; permissions, brand and DNS that come from above change at once. Also `PUT /api/admin/accounts/{id}/parent`.
- **Line defaults in a package** (card **Line defaults**): **Allowed countries**, **Allowed apps (user agent)**, **ISP lock** and **Allow VPN** that every new line of the package starts with, however it is made (team, reseller, shop, test line, activation code, API); imported lines keep their own. MAG lines take no apps: a box is not an app. **Allow VPN** on a line is set by the team only. Extending with the same package changes nothing; another package gives its defaults only where the line has no value of its own. Changed defaults reach existing lines with **Apply to its lines…**, which first says how many change. **Line types** says whether a package is for lines, MAG lines or both; a line of the other kind cannot be made with it or moved to it, and the shop offers it without the choice of device. The API gives these fields for packages and lines.
- **Restrict access for many lines** (**Restrict access** in the bar of selected lines and in **Mass Edit**): countries, addresses, apps, ISP lock (also **Reset the provider**) and VPN, each on **Leave as is** until you change it, with the number of lines that change before you apply.
- **Delivery of a line** (card **Delivery** in the line's form, as defaults in a package's **Line defaults** and in **Restrict access** for many lines; the team's to set): a **Preferred stream server** the line's viewers go to when it can serve them and has room, else the normal choice; the **Output formats** its players may ask for (**MPEG-TS**, **HLS**, **Web player**; playlists and the player API offer only those, a request for another one is refused and listed under **Refusals**, and the form warns before the web player or all apps are locked out; MAG lines always play on their box); and what happens **When all connections are in use**: refuse the new address as before, let it in and end the oldest or the longest-running connection, or **One home** (all connections in one home at a time, another home is refused or takes over; a device with an IPv4 and an IPv6 address is one home). A viewer changes channel as always, with every rule. A device that lost its connection this way gets none back while the others watch and plays again as soon as one of them stops, so two devices do not end each other in turns. **Live Connections** says why a viewer is not on the line's preferred server. The API gives `prefer_server`, `out_formats` and `conn_rule` for lines and packages to the team's keys, and `player_api.php` adds `web_player`.
- **Access text** (**Settings › Playlist & API**): one text per language with placeholders for the server address, login, M3U link, portal address, expiry, package and your app links, with a preview for an invented line. **Copy access** and **Share** in a line's **Access** dialog give it filled in for that line, in the line's language. Resellers can write their own under **My Account**. An account that may not read line passwords gets no access text. The panel sends nothing.
- **Turn a line into a MAG line and back** (**Actions** of a line): the line keeps its package, expiry, bouquets, customer and history. The window says first what stops working and ends open sessions; back, the line gets a new user name and password. Refused where extra connections (also those of an open order) or a restream package would be lost; resellers only for their own lines with a package for all line types, at no cost.
- **Country rule for the whole panel** (**Settings › Countries**): allow only some countries or block some, for every line. A line's own allowed countries and **Never block** win, and viewers whose country is unknown pass. Before saving you see how many lines used in the last 7 days would have been refused. Refused viewers see the "blocked" video.
- **User agents:** an entry is **Contains** or **Exact** (the whole user agent), and the switch **Refuse clients without a user agent** is new (off). Existing entries work as before.
- **Refusals** (**Monitor › Refusals**): what the panel refused where viewers come in, over all lines, counted per hour, reason, line and address (IPv6 by its /64 network), with filters, the top addresses and networks, and **Block IP**, **Never block** and **Open line**. Attempts with a user name that matches no line are counted without the name; passwords and links are never kept. Kept for 30 days (**Settings › Data & logs**). What a stream server refuses on its own is not listed.
- **Networks your lines came from** (**Settings › Networks**): the networks of the last 30 days with their lines and refusals, a mark for hosting networks, and **Block** and **Never block** per row.
- **More devices:** the **Access** dialog of a line and the customer area give the channel list in the format of satellite receivers and older devices (older Enigma2 images, GigaBlue, Ariva, Fortec, Geant, MediaStar, Octagon, Revolution, Spark, StarLive, Zorro and others, and two plain lists), with link, download and a short setup hint. Links with these `type=` values from another panel go on working; `key=live,movie,series` narrows a list. The channels in these lists keep links that do not expire, as a receiver loads its list once; movies and series get the links you chose under **Stream links in playlists**.
- **Addresses of older panels** (**Settings › Playlist & API**): `/panel_api.php`, `/enigma2.php`, `/epg/<user>/<password>` and `/player_api/<user>/<password>/<action>` for receivers and apps that were set up on another panel. Each has its own switch and is off until you turn it on; under it you see how often lines asked in the last 30 days, also while it is off.
- **Details by hand:** **Edit details…** on a movie's or series' page lets you type title, year, date, plot, genres, cast, director, country, runtime, rating, trailer, poster and backdrop yourself, and an episode's title, plot, date and picture; a season can have its own name, plot and poster. Pictures by address or uploaded. A field you typed is marked **Your own** and stays when metadata is reloaded or the match is fixed; **Use the found value** gives it back. The apps show the changes at once. Your own fields go along when a title is split by language or when copies of a film are merged; an uploaded picture nothing uses any more is removed after a day.
- **Matching rules** (**Settings › Integrations › TMDB**): a new movie or series with a title TMDB does not find is looked up under another title, or is the TMDB title with the number you give. The title is entered as it stands in the file name or playlist (with language tag, year and quality) and read as the import reads it.
- **One movie, several languages:** titles that are the same movie or series are its **Versions** (the card on a title's page), by their TMDB number or by hand with **Same title as…** and **Separate**; **Group automatically** takes a decision by hand back. Nothing is merged or deleted and every id keeps working. **Maintenance › Tools › One title per film** groups the titles you already have, with a preview and **Undo**. Grouping alone changes nothing a viewer sees. With **Settings › General › A title in several languages** on **One per title** (or per line) the apps, the playlist and the portal list a movie once, by the **Content language** of the line or its bouquets, else the main version, and a watch position counts for the movie; **Each language**, the default, lists and counts as before. `get_vod_info` and `get_series_info` give the `versions` a line may see.
- **Languages in the web player:** a movie or series that is there in several languages shows them on its page ("Deutsch", "English", "English (4K)"), and while it plays **Audio & subtitles** holds the file's audio tracks and the other versions in one list. Another language goes on at the same position, and returns with a message when it does not play. A series keeps its language; an episode it lacks there plays in another one and says so. On lines with **One per title** a title stands once in the lists, in **Continue watching**, the favourites and the search, also under its name in another language; on lines with **Each language** the lists stay as they are and the page offers the other versions. In the customer area such a line's customer sets its **Content language** (**Self service**, **From the provider** = yours), and **Library › Player preview** lists as the line does, with the languages of each title. `get_vod_streams` and `get_series` give `other_versions` and `other_titles` on lines with **One per title**, `user_info` gives `vod_listing`.
- **Damaged sources:** the stream servers check every packet of a source. A damaged packet is left out and the ones around it stay in place, sources with 192- and 204-byte packets play, and a channel whose source keeps delivering damaged data shows **Damaged input** with the numbers of the last minute in the live streams list and the channel editor (also as an issue filter). With **Change source when the picture freezes** such a source is left for one that is clearly cleaner, when the damage is proven and still goes on. **Update your stream servers** for this.
- **Sources that log in or hand out short-lived addresses:** a cookie set on a redirect is kept for MPEG-TS sources as well. When the addresses of an HLS source run out, the server asks the source again and plays on without a break. After two answers in a row without any data the next source plays.
- **Keep running** (channel editor, **Advanced**): the channel runs without viewers, all day or every day between two times in the panel's time zone, so the first viewer gets the picture at once. It holds one provider connection all the time; when a provider's enforced limit is reached, a viewer's channel comes first. Off unless you turn it on; not with **Direct stream**. **Update your stream servers** for this. A channel of a provider with a connection limit that is not enforced is not kept running. Kept channels start one after the other, about five a second.
- **Advanced options for many channels** (**More › Advanced options** in the channel list and under **Mass Edit**): delivery, transcoding profile, recording, Minute Delay, **Keep running** and the other options of the **Advanced** card for the whole selection. Every option stays as each channel has it until you change it, and the window counts the channels that will change and names those that cannot before anything is applied. A channel that cannot have an option (transcoding with a direct source, say) is refused with the reason.
- **Move a server's channels** (**Move its channels to…** under a server's **Settings**): another server takes its place in every channel's server list, with the same source and relays. You see first which channels move and which stay, and why. **Mass Edit › Streams** has a **Server** filter. The move is one step (all of the list or none), and the window warns when the other server is not connected or when catch-up recordings and Minute Delays stay behind.
- **Tools:** **Delete test lines**, **Delete lines never used** (created more than 7 to 365 days ago) and **Restart channels without sound or picture**. The two that delete take only what is certain: a test line made from a trial package whose end was never moved beyond the trial, and a line made since this panel notes the first use (this update) that was never used. Lines with an order, credits or a billing ID behind them, imported lines and lines somebody is watching on stay; of a reseller's lines only untouched test lines are taken. A run deletes only what its list showed and what still qualifies, the log names the deleted lines, and the tools that delete lines need write access to **Lines & packages** too.
- **Faster channel change (Start buffer):** a new viewer of a running channel gets the last seconds at once, so a player that fills its buffer before it plays shows the picture right away and keeps that reserve. **Settings › Streaming › Start buffer**: **Automatic** (3 seconds, 5 for players built on FFmpeg, none for VLC), **Off**, or 2, 3, 5 or 8 seconds; a channel can have its own value under **Advanced**. The viewer stays about that far behind live. A channel that is not running starts as before, and restreamer lines, recordings and Minute Delay are left alone. The first viewer who asks for a running channel as HLS finds its first segments ready. **Update your stream servers** for this.
- **Movies and episodes at watching speed** (**Settings › Streaming › Delivery speed of movies and episodes**, off until you turn it on): keeps a program that downloads whole files from filling your servers' network line. A film starts at once, its first three minutes go out as fast as the player reads and a skip is as fast as before; after that it is sent at 3, 5 or 8 times its own bitrate, per viewer. Only files imported into your library are slowed, whose bitrate the panel has measured; titles passed on from a provider, previews in the panel, restream lines and copies between your servers never are. **Update your stream servers** for this.
- **Restream suspects: Copies the library.** A hint with 40 points, which alone does not notify the team: a line fetched 20 or more movies or episodes nearly whole, at least 24 hours of film, in less than half the time its connections need to play them, for example "Fetched 41 titles, 63 h of film, in 5 h". Nothing is blocked by itself; the manual says what the rule finds and what not. What a stream server sends is counted once that server is updated.
- **Cloudflare check** (**Settings › Origin protection** and **Check Cloudflare** per domain under **Settings › Domains**): asks each domain the panel answers on through Cloudflare the way browsers, apps and boxes do and finds the usual faults: SSL/TLS mode Flexible, no valid certificate, Always Use HTTPS, a visitor check or block in front of the player API, playlist, guide or portal, answers from Cloudflare's cache, rewritten pages, a stream server or Main's video behind the proxy. Each fault says what it does to customers and where to change it at Cloudflare. All domains are checked side by side in under a minute. For a stream server's domain the entry reads **Check: proxied by Cloudflare?** and tells only that.
- **Fix a Cloudflare setting from the panel:** with the permissions Zone Settings and Bot Management on the API token (optional), the check reads the zone's settings and the owner can change a wrong one with **Fix it…**. The dialog names the zone, says that the setting counts for every name in it and what that means for them; the panel then changes only that setting, writes it to the audit log and never changes anything by itself. For the encryption mode it first makes a TLS handshake with this server and offers Full (strict) with a valid certificate, Full with another one, and no change when the server has no HTTPS for the name. The token for DNS records alone stays enough for everything else.
- **Main behind Cloudflare, step by step** (**Settings › Origin protection**): seven steps that show by themselves whether they are done. The page and the dashboard tell you when one of your names runs through Cloudflare while the **Cloudflare mode** is off, and when the mode is on but nobody comes through Cloudflare; both count the requests of the last two hours to your own proxied names. The switch in the notice opens a dialog that says what changes, and it takes no address for viewers away. The panel works fully without Cloudflare, as before.
- **Large uploads behind Cloudflare:** when you open the panel through Cloudflare and pick a file above the limit (guide file, playlist, recording, backup for an import, film), a dialog names the limit and offers **Send anyway**. With the API token the limit is your zone's own, otherwise 100 MB (Free and Pro plans). A guide file that is not ready after 90 seconds answers a player behind Cloudflare with "try again in a minute" and goes on being built.
- **Subtitles after the import** (**Subtitles** on a movie's page and next to each episode): **Upload** a `.srt` or `.vtt` file, or **Search subtitles** at OpenSubtitles with your own account (**Settings › Integrations › OpenSubtitles**) and take one. The title's file on your stream servers gets it within about a minute without being converted again; players show it in the HLS address (`.m3u8`). **Get missing subtitles** fills a season. If you turn it on, new titles of the libraries you choose get the subtitles they lack by themselves, within a daily number of downloads you set. The account's downloads are not used up by a fault: each file is asked for once, a download link whose file did not arrive is read again instead of being paid for again, and after three failures in a row fetching by itself stops for six hours and the card says so. Titles that play from a provider's link show added subtitles in the web player only. **Update your stream servers** for this.
- **Guide suggestions** (card **Suggestions** on the EPG page): where a channel's name fits a guide channel only roughly (another feed such as +1 or East/West, HD against UHD, a call sign, a missing country or number), the panel proposes it instead of linking it. You see what is on there now and the reason, and **Accept**, **Reject** or **Choose another…**, also for many rows. Your answers are remembered under the channel's name and country, so a playlist imported again gets the guide you chose and nothing is proposed twice, and a channel of the same name from another country is asked about instead of getting it; **Decisions** lists them and can forget them.
- **Guide matching** reads more spellings as the same name: codec and quality words, "one" and "1", "&" and "and", words written together or apart, and the call signs of US and Canadian local stations. A number stays part of the name and a country is never crossed; a name that is only a number, and a name without the word before its colon (unless that is a country, a language or a quality word), are proposed and never linked by themselves.
- **Guide languages** (**Settings › General**): a guide that gives titles and descriptions in several languages is kept in the languages you tick. A live category and a channel choose theirs (**Guide language**); a line with its own content language gets that one first. With nothing ticked, everything stays as before.
- **Placeholder programme** for channels without a guide (per live category, off): apps show a programme with the channel's name in blocks of 1 to 6 hours instead of an empty row. Its blocks begin at midnight in the panel's time zone and reach two days ahead. It is made when an app asks and never stored.
- **Internet radio:** a live channel can be a radio station. The stream server reads MP3 and AAC over HTTP (Icecast, Shoutcast, also older servers and `.m3u` or `.pls` addresses) and passes the sound on as MPEG-TS and HLS without a picture; **Check** says when a station sends sound that cannot be passed on (Ogg, FLAC, WAV). With **Radio station** in the channel editor, playlists mark it with `radio="true"`, the web player shows its logo, and the channel list can show radio or television only. Apps get it in the live list like every channel; **Settings › Playlist & API › Announce radio stations to apps as radio** (off) gives it the type `radio_streams`, which apps without a radio section no longer list. A playlist's `radio="true"` and `tvg-type="radio"` are taken over on import.

### Changed
- **A test line that is extended becomes a normal line**, also without a package: by days, by a new expiry date or through the API. It then gets expiry reminders, counts as a test that became a paying line, and no longer counts against a reseller's running test lines.
- **Tools › Delete expired test lines** leaves test lines with an order or a billing ID. **Delete expired lines** takes at least 1 day. A run of a tool that deletes lines follows its list (the lines shown, or the moment the list was made), and these tools need write access to **Lines & packages** besides **Settings**.
- **Less processor time per viewer:** a stream server hands a viewer new data for every 64 KB or every 20 ms, not for every piece a source sends.
- **Visitor addresses behind Cloudflare:** with the **Cloudflare mode** on, the panel takes the visitor's address from Cloudflare for every request from Cloudflare's networks, as before. With the mode off it now does so for requests to your own names that the panel itself found "Proxied" (looked up in the background); for any other request from Cloudflare's networks the address is Cloudflare's, no ban is written for it, and such requests are limited by that address. A header that names a private, local or Cloudflare address never counts. Main's own address is its address for viewers while that name is not "Proxied", with the mode on or off. The manual names the firewall and Authenticated Origin Pulls as what makes sure that only your zone reaches the server.
- **Answers are not for shared caches:** every answer of the panel that sets no caching rule of its own now carries `Cache-Control: no-store`, so a proxy or CDN in front of it keeps no answer with a line's data or a sign-in.

### Fixed
- **MAG lines and extra connections:** the shop no longer offers extra connections for a MAG line, which is one box with one connection.
- **Logo library:** logos with a percent sign in their name can be used.
- **Channel offline video:** it was offered in the settings but never played. It now plays when a channel's sources fail or no stream server can take the viewer.

## [2.0.7] - 2027-01-01

Channels with a slow or uneven source start and stay on, long lists open at once, faulty files can be dealt with together, and a disk that is not mounted no longer costs films or recordings.

### Check after the update
- **Free trials in a reseller's storefront count towards the reseller's test lines**: per day and at the same time, as set for the account, its group or under **Settings › General** (5 a day and 20 at the same time unless you changed it). Raise the numbers where a shop hands out more.
- **Update your stream servers** (**Servers → Update agent**): several of the fixes below come with their new version.
- **Figures of your resellers** rise where lines are created or extended without a charge, and credits used rise where unlimited plans are charged: both were left out before.
- **11Pay:** orders open for more than 30 days are checked once more and closed within about an hour.
- **Films imported earlier whose sound broke off** after a change between stereo and surround have to be imported again (**Replace file**).

### Added
- **Renewal reminders for test lines** can be set: from which length on a test gets the e-mail (24 hours unless you change it), all or none. A test is reminded once half of its time is over, not right after it began.
- **Open the backup early** (**Settings › Streaming**, on): when a channel starts and its main source sends nothing for 1.2 seconds, the first backup is opened beside it, and whichever has a picture first plays. Only when the provider has a free connection for it; providers with a limit you do not have enforced are left out. **Update your stream servers** for this.
- **Change source when the picture freezes** (**Settings › Streaming**, on): when the picture of a running channel stands still or its sound is gone for about half a minute, the next source is opened beside it. It takes over only when its own picture moves and it has sound, so a still picture that the broadcaster shows changes nothing. Only when the provider has a free connection for it. **Update your stream servers** for this.
- **HLS sources with fMP4 (CMAF) or audio-only segments** play: H.264 or HEVC with AAC, AC-3, E-AC-3 or MP3, and `.aac` segments, also as a separate audio track, without FFmpeg. Sources encrypted with SAMPLE-AES or DRM are still refused, with the reason. **Update your stream servers** for this.
- **Preferred viewers** of a stream server (its page, **Settings**): choose by country or internet provider (AS number) which viewers a server is for. **Prefer** sends them there first while it has room, **Only** keeps everyone else off it. Applies to channels, movies and episodes; catch-up and Minute Delay play from the server that recorded them. Servers without a rule work as before.
- **Connections** shows how often a viewer's own connection was too slow and the picture jumped ahead, so you can tell a viewer's slow connection from a faulty channel. **Update your stream servers** for this.
- **Live pictures:** the live streams list and the channel editor show a small, current picture of every running channel, renewed about every 45 seconds. It is made from what the server is already playing: no provider connection is opened and no channel is started for it. Adult channels and channels passed on as Direct stream have none. Turn it off under **Settings › Streaming**. **Update your stream servers** for this.
- **Messages on set-top boxes:** the message to all lines and the expiry notice now appear on the box's screen too, once per text, the notice in the line's language. **Send message** writes to one line (its menu or page) or to many (bulk bar), for resellers on their own lines and those of accounts below them, and shows whether the box has fetched it.
- **Server clock:** the panel compares each stream server's clock with its own and warns, with what to do, when it is off. A wrong clock turns viewers away although the channel works.
- **EPG:** a channel's guide goes on with the next source after the last programme of the first one, or when the first lists nothing for it.
- **Web player:** a title can be requested in all five languages; the player's own is chosen first when the panel has a library in it.
- **Custom channels:** **Add titles** has **Show more**, so every title of a library can be reached.
- **Unsaved text:** the panel asks before you leave an unsent ticket answer or escalation, a changed storefront post, **Permissions & Prices** or the e-mail template editor. Customers are asked in their area too.
- **IP history of a line:** **Refused lately** shows why a line was turned away, with time and address, now also when it had reached its connections. Resellers see it for their own lines.
- **EPG from a file:** an XMLTV source of your own can be a file you upload (plain or gzip, up to 256 MB). The panel keeps it and reads it again at every refresh; a new file replaces it and is imported at once.
- **Fix match** takes a title's TMDB number or its themoviedb.org link.
- **Sources:** `rtp://` is read like `udp://`.
- **Content languages:** Portuguese (Brazil), Spanish (Mexico) and French (Canada).
- **Web players on other websites** can play your lines: the player addresses allow requests from any origin.
- **Search (Ctrl K / ⌘ K)** also finds lines by MAC address, notes and the customer's e-mail.
- **Customers:** the list has pages, and its search and sorting cover all accounts. `GET /api/admin/customers` takes `page`, `per_page`, `q`, `sort` and `dir`; without `page` it answers as before.
- **Movies and Series:** select titles with a faulty file and check their files again or delete them together. Before deleting, the panel says how many files go and how many titles leave the library. Files on a server that is not connected stay.

### Changed
- **Thumbnail server** of a channel: it makes the channel's picture while it runs the channel, and no longer pulls the channel for it.
- **Updates of the stream servers** stop at a failure: when the new version does not work on one server, the others wait until at least as many servers run it as failed, and a server counts as updated only once its new agent has stayed connected.
- **Free trials** of a reseller's storefront keep to the reseller's limits for test lines, and are not offered when it may make none. Trials of your own storefronts have no limit, as before.
- **Replace file:** the new file is checked before it takes over. If something is wrong with it too, the old file stays, and you choose: delete the new one or use it all the same. **Update your stream servers** for it.
- **Parental PIN of a box:** shown only to who may change the line. The **Viewer** role and read-only API keys see that one is set.
- **Web player:** lists and details that could not be loaded say so and offer **Try again**; recently watched channels keep their order while the list is open.
- **Newsletter:** while the number of recipients is loading or could not be read, the page says so instead of showing 0.
- **Lines:** the list, its search and its counts are loaded a page at a time, so it opens at once on panels with many thousand lines. **Select all** selects every line the filters match.
- **Playlists:** entries ending in `.mkv`, `.mp4`, `.avi` or `.m4v` are imported as films, unless the playlist calls them a channel. Channels already made from such files stay channels. A group's remembered choices may have to be made once more at the next import.
- **Owner of a line:** for a customer choose **A customer …**, then search by e-mail or name.
- **Reseller reports** also count lines created and extended without a charge, test lines included. This counts from this update on.
- **TMDB:** a title is only matched when its name is similar or its year is at most one year off. Otherwise it stays without a match, where you can choose one. Titles already matched stay as they are.
- **11Pay:** an order still open after 72 hours is checked every hour. After 30 days without a payment it is closed, and its coupon and reward balance are free again.
- **Dashboard, tools, live connections** and the API's statistics no longer load every line to count them.
- **Imports** wait while catch-up recordings on the same disk are deleted for space; new files go to another server that has room. **Update your stream servers** for this.
- **Staff with the right for movies and series** can check and delete a title's file and use its new file. Importing and replacing files still takes the right for the servers.
- **Short pauses of a viewer's connection:** a player that receives nothing for a few seconds goes on where it was, up to 12 seconds back, instead of jumping ahead. Channels start as fast as before. **Update your stream servers** for this.

### Fixed
- **Channels that broke off every few seconds** although the source was fine: sources that send several seconds at once and then pause are played through. Before, each pause counted as a failure and the source was opened again and again. **Update your stream servers** for this and the next three points.
- **Sources that need a few seconds to their first picture** start, instead of being given up after 1.5 seconds.
- Sources that send much faster than real time are slowed to real time instead of being passed on to every viewer at that speed.
- HLS sources whose playlist names a far too long segment length lose no more pieces.
- **Two people on one line who change channels at the same moment** no longer end each other's channel, when their players differ.
- **Restarting the panel** (an update, for example) while somebody changes channels no longer ends the channel they went to.
- **24/7 channels keep to their guide:** a channel that fell more than 10 seconds behind catches up at the next title. **Update your stream servers** for this.
- A change of the server's clock no longer stops channels too early, keeps them running without viewers or deletes their catch-up. **Update your stream servers** for this.
- **Web player:** a paused live channel can be started again, and a film asked for again plays. Playback stopped by a lost connection starts again when the connection is back. On an iPhone, films continue where you stopped. The counts of favourites and recently watched leave out removed and locked titles.
- **Newsletter:** a draft opens with its last saved text, and text typed during a save is no longer lost.
- **Checkout:** the pay button waits for the price of the chosen plan and coupon, so a coupon just applied is always in the order. Orders by message show the price in the usual format.
- **Renewal:** checking a coupon no longer changes the payment method.
- **Mass edit:** **Replace URL** applies exactly what the preview showed.
- **Tickets:** the line beside a ticket shows its new state after an action. In a customer's new ticket, choosing another line clears the chosen channel.
- **Customers:** notes are also saved when the window is closed with Escape.
- **Custom channels:** changes made while the programme is being saved are kept.
- **E-mail templates:** the preview always shows the latest text.
- **Lists:** deleting a bouquet, deleting or extending a line and an import update every list they affect.
- **Copy buttons** work on a panel opened over plain HTTP.
- **Two episodes in one file** (`S01E01E02`): the file plays for both.
- **Episode names** such as `T01E05`, "2. Staffel 5. Folge" and, in series groups, `Show E05` are recognised; a TMDB tag in a series' name is used.
- **Playlists:** groups given by `#EXTGRP` and values in single quotes are read.
- **MAG boxes:** a channel in several categories stands once in the list of all channels and in the favorites.
- **Customers** beyond the newest 5,000 can be found and chosen as a line's owner, and a ticket can name a channel beyond the first 5,000.
- **The daily channel report** keeps its day until it is sent: when the mail server refuses it or the panel restarts, it is tried again every 30 minutes.
- **Webhooks:** lines deleted by a cleanup tool send `line.deleted`; lines disabled for account sharing send `line.updated` and `line.suspended`.
- **Title sync** tries a failed download again after 30 minutes.
- **Credits used** are the same on every page, the fee of an unlimited plan included.
- **VOD overview:** titles are counted on their day in the panel's time zone.
- **Lines bought in the shop** have the customer's language.
- **New lines** are saved together with their PIN, network rules and VOD mode, or not at all.
- **Referral rewards** go to the order that was paid first.
- **Orders with nothing to pay** need no payment method.
- **A library whose disk is not mounted** is noticed, also with a single title or after a restart. Nothing is imported or deleted there until it is back; then its marked files are checked at once. **Update your stream servers** for this and the next three points.
- **Imported films whose sound changes between stereo and surround** keep their sound.
- **A film is no longer called too short** because its subtitles run longer.
- When something else fills the recording disk, the stream server no longer deletes all catch-up.
- **Movies and Series:** "back" keeps search, filters and page; the numbers on the tabs follow the filters; titles an action failed for stay selected; no empty page after deleting; titles can be selected on touch screens; **Check again** shows its result by itself.

## [2.0.6] - 2027-01-01

Changing channels is instant, faulty movie files are found by themselves, the web player plays the next episode, and the dashboard says what waits for you.

### Check after the update
- **Update your stream servers** (**Servers → Update agent**): the faster start of channels and the check of movie files come with their new version.
- **Playlist links change once.** Apps load the list again by themselves or on refresh; from then on a channel keeps its link.
- **Webhooks without chosen events** now also get the new events for channels, servers and tickets. Choose the events under **Webhooks** if the receiver cannot use them.
- **Rights of your staff:** notification channels and ticket settings are for the owner and admins, e-mail protection needs **Payments** and **Settings**.
- **MAG lines:** the parental PIN of a box can now be set per line. Without one it stays 0000, so set it where a household needs it.

### Added
- **Web player, movies and series:** the speed can be chosen from 0.5× to 2× (catch-up too), at the end of an episode the next one starts after 10 seconds unless you cancel, also across seasons and in fullscreen, and a title's page shows **More like this** and its **Trailer**.
- **Web player, live:** type a channel's number to go to it, go back to the last channel with **L**, and watch the programme on air **From the start** on channels with catch-up.
- **Web player, keys:** keyboards, headsets and the lock screen show what plays and control it. **?** lists all shortcuts.
- **Time to the first picture:** the **Processes** tab of a server shows for every channel how long it took when it was last started, and the middle value of all of them.
- **Faulty movie and episode files are found and shown.** A film on your own servers has no second source, so each server now checks its files: missing, unreadable, changed, cut short by an incomplete download, without a picture, or damaged inside. The title, the poster, the new tab **Faulty file** and VOD OS show it, and an incident is raised. **Update your stream servers** for this.
- **Replace file:** import a new file in the place of an old one. It takes the title over once it is ready, and the old file is deleted; posters, categories, favorites and where viewers stopped stay. **Delete file** and **Check again** are on the title's page, too.
- Dashboard: **Last 24 hours** shows the most viewers, the peak bandwidth and the data sent, compared with the day before. **Waiting for you** lists provider accounts that expire or are full, orders, tickets, reports, lines due for renewal and requests; each entry opens its page.
- Search (Ctrl K / ⌘ K): **Import M3U** and **New ticket**, restarting a channel (type `restart` and its name), movies and series, reseller accounts and single settings. With nothing typed it starts with the pages opened last.
- Lines and Live Streams: **Views** keeps the current filters under a name, per account in your browser; open, rename and delete them there.
- Lines: **Columns** chooses what the list shows; your browser remembers it.
- MAG lines: every line can have its own **Parental PIN of the box** (4 digits, 0000 until one is set), by the team or the line's reseller.
- **API v1: channels, bouquets, categories, movies and series.** `GET /channels` and `GET /titles` come in pages with search and filters; `/titles?updated_since=` tells what is new. Resellers get what their lines may contain, the team everything, with each channel's state and viewers. Source addresses, providers and servers are never in an answer.
- **API v1: figures and servers.** `GET /stats`: lines, viewers and (for the team) channels by state; a reseller gets its own figures. `GET /servers` (team): state, viewers, load, bandwidth, version and problems of each stream server, without addresses.
- **API v1: extend a line by days.** `POST /lines/{id}/extend` for the team and for resellers on an unlimited plan, as in the panel.
- **Webhooks for channels, servers and tickets.** `channel.down` and `channel.up`, `server.down` and `server.up` go out with the panel's own alert, so a short drop sends nothing; only the team gets them. `ticket.created` and `ticket.answered` go to those who may read the ticket, without what was written. A webhook without chosen events gets the new ones too.

### Changed
- **Web player:** titles you have begun are in a row of their own at the top of **Movies** and **Series**. A series leaves it after its last episode.
- **The picture comes sooner when a channel is already being watched.** A player gets about a second of the channel at once instead of waiting for it to arrive. With HLS the first segment is ready sooner when the channel runs already. **Update your stream servers** for this.
- **A channel whose main source is down opens at once.** When the main source delivered nothing just before, the next start begins with the backup, for 5 minutes after the failure. **Start** and **Restart** still try the main source first.
- Rights follow the page: notification channels and ticket settings are for the owner and admins, the ticket numbers for the owner, e-mail protection asks for **Payments** and **Settings**, the ticket mailbox for **Settings**.
- On a phone the connections of a line stay on one row, and **Columns** offers only the columns the window has room for.
- **API rate limit headers.** Every answer to an API key has `X-RateLimit-Limit`, `X-RateLimit-Remaining` and `X-RateLimit-Reset`; `Retry-After` of a 429 is the time really left instead of always 60 seconds.
- **Changing channels is instant on a full line.** On a line with one connection the next channel takes the place of the last one at once, with HLS too; before, it was refused for up to half a minute. On a line with several connections the next channel starts at once as well, and what the other devices watch goes on. **Update your stream servers** for this.
- **HLS starts up to 2 seconds sooner** and runs closer to live, on channels with a keyframe every 1 or 2 seconds: their segments are now 2 seconds long instead of 3 or 4.
- On a line with one connection, a second device in the same home now takes over instead of being refused, as with movies. Devices at other addresses are refused as before.
- **Reward balance:** the first credit can be given on the customer's page, before the customer has any.
- **Credit ledger:** older bookings can be loaded.
- **Playlists keep their addresses:** a channel has the same encrypted link each time an app loads the list, so apps that tell channels apart by the link keep favourites and history. The links change once with this update. Links that expire or are tied to an address are still made anew each time.
- **Catch-up in playlists:** channels with catch-up say so in the M3U list, for apps that can ask for past programmes from it.
- **Playlists load faster:** the M3U list is sent packed to apps that ask for it, and the plain HTTP address of a panel with a domain packs its answers too.
- **Catch-up on a full line** waits for the place of the channel just left, as live channels and films do.
- **MAG-compatible boxes:** favourite films and series are kept, and long film lists open faster.
- **Web player:** the list of past programmes goes back as far as the channel's catch-up.
- **Webhooks:** lines bought or renewed in the shop send `line.created` and `line.extended`, with the order's reference in `order`. Trial lines send the same data as other lines.
- **Lists stay as you left them:** the filters of **Lines** and **Tickets** are kept in the address, and after saving a line, channel or VOD stream you are back in the same filtered list.
- **Unsaved changes:** packages, newsletters, 24/7 channels and new tickets ask before you leave the page, as lines and channels do.
- **Tickets:** more than 50 tickets can be loaded, and a filter without a match says so and can be reset.

### Fixed
- **Web player:** a programme still on air that is watched from catch-up goes on to its end instead of stopping where it was when opened.
- **Changing channels when the provider has no connection left:** the next channel gets the connection of one nobody watches any more; on a line with one connection also that of the channel just left. Before, there was an error for up to a minute.
- **A source that does not answer** no longer keeps viewers waiting for a second try: the backup source plays after 5 seconds instead of 10. A source that sends data but no picture is left for the backup source too, after 15 seconds.
- **Several servers:** while a source pauses or changes, viewers on the other servers are no longer shown the last seconds again.
- **HLS:** a channel that does not start is answered after 8 seconds instead of 16.
- **Viewer role:** the **Servers** page opens and shows how the servers do, without their addresses. Webhooks are shown to those who manage them.
- **Replace URL:** the provider filter also finds a provider's addresses among the backup sources of other channels.
- **TV guide:** a programme for which the guide gives no end runs until the next one of its channel when that starts within 6 hours; before, it always ended after 30 minutes. Counts from the next import.
- **Renewing in the customer area keeps the extra connections** of a line, with their price; before, the renewal took them away without a word. When fewer connections would be left, the page says so.
- **Extending lines:** a reseller no longer pays to extend a line the team has banned, and restream lines are extended by days only. In bulk such lines are left out and counted.
- **Coupons:** a code that an open order still holds is shown as not valid at once, not only when ordering.
- **Tickets:** an answer that was begun stays with its ticket when you follow a link to another one, Ctrl+Enter pressed twice sends once, and tags are only saved when you changed them. **Largest attachment** now counts in the forms too.
- **Reward balance of a customer:** amounts such as "1.234,50" are read as they are meant, Enter pressed twice books once, and a refused booking says why.
- **Web player:** channel up and down no longer goes round in circles when a channel is in several categories, and each channel is once in **All channels** and in the guide. A film finished on another device leaves **Continue watching**.
- **TV guide:** channels are matched to the guide when their id differs only in capital letters.
- **E-mails:** alerts, ticket answers and reports carry their link on panels without an address of their own too. Expiry dates in e-mails follow the time zone of the panel.
- **Incidents:** an alert of a provider account closes about half an hour after the problem is over, not after up to two days. A domain that stays down keeps its incident open. When the database does not answer for a moment, problems that are still there are no longer reported as solved.
- **Backups:** when files of the panel cannot be read, the backup is made without them, and the page, the health report and the alerts say how many are missing.
- **Scheduled restarts of channels:** when very many channels restart at the same time, those due meanwhile are no longer left out, and times shortly before midnight count too.
- **Library:** a series whose seasons did not all come from TMDB is filled in later instead of staying incomplete.
- **Server:** `iptvos uninstall` works when the data folder is a disk of its own or a link, a download that was cut off says so, and `iptvos update --channel` waits long enough for the answer.
- **Cleanup of old rows:** a failed cleanup is logged and tried again after 30 minutes.
- **Lists that could not be loaded say so,** with **Try again**, instead of looking empty. A long list no longer jumps back to its first page when a row is added while you read it.
- **Mass edit of resellers:** the number of selected resellers is the number that is changed, and those that failed stay selected.
- **Numbers** such as sizes, bitrates and ratings are written as in the language of the page. Confirmations are read out by screen readers with their title and text.
- **Actions that fail say so** in many more places, such as deleting a ticket category or checking a domain.

## [2.0.5] - 2027-01-01

More than a hundred repairs, and three new things: a second place for your backups, playlists that keep themselves up to date, and renewals in one go.

### Check after the update
- **Max viewers counts everybody.** Viewers of catch-up, Minute Delay, Direct Stream, movies and episodes now count too; before, only those of running channels did. A server with a tight limit may refuse viewers sooner: raise **Max viewers** if it has room. **Max bandwidth** also holds for movies and older recordings now.
- **Notes on accounts are the team's.** Resellers keep their own note about the accounts below them, and it starts empty. The notes written so far stay with the team.
- **Storefront sales of a reseller on an unlimited plan cost no credits**, as in the panel. When the plan is unpaid or full, the storefront does not sell.
- **Unlimited plans:** extending an expired line now needs a free place in the plan, like a new line.
- **More titles at the next import.** Movies and channels with names in Cyrillic, Arabic and other scripts that were skipped as duplicates by mistake now appear. Movies made from names such as "S01 EP02" move into their series when their group is imported as series; their watch positions and old player ids stay.
- **Old movie links.** A title imported before 2.0.4 whose link the provider clearly gave to another movie is switched off instead of playing the wrong one. If it was right after all, choose **It is the same title** on its page.
- **Abandoned checkouts** now also remind customers of an unpaid renewal. Look at the text under **E-mail templates** if you use it.
- **XUI import:** the first repeated run after the update may put back channels and categories you took out of a bouquet, once. From then on they stay out.
- **Categories by year:** a panel that ran 2.0.4 or older into 2027 has made its ready-made categories of the newest years anew. Look at **2027** and **2021–2026** under **Categories**: put them into their bouquets again, and set their place and name if you had your own. From this version on they are carried over by themselves, in every new year.
- **Update your stream servers** for the repairs of channels, recordings and data counters. Channels keep running until then.

### Added
- **Copy backups to a second place:** an SFTP server or an S3 storage (**Backups**). Every backup is copied there, you choose how many copies stay, and a copy that fails is reported and tried again.
- **Playlists add their new entries by themselves.** Switch it on for a provider and new channels, movies and episodes arrive once a day, with the category, servers and catch-up their group has now. More than 200 at once (your number) wait for your approval, new groups are only named, and what you deleted or left out does not come back.
- **Remove channels their provider no longer lists** in one step on the provider's page. Nothing is removed by itself.
- **Due for renewal**, a list of the lines that end within 7 days or ended in the last 7. **Extend** many at once, each with its own package, with the total shown first. Resellers open it from their dashboard and from the daily e-mail.

### Changed
- **Webhooks survive a restart.** Waiting events and retries go on afterwards with the same delivery ID, for up to 24 hours.
- **Stop keeps the recordings.** Catch-up of a stopped channel plays on; a disabled channel is still taken away completely.
- **Leaving a line or a channel with unsaved changes asks first**, also with Cancel and Back.
- **Dates, numbers and prices** follow the language of the panel everywhere.
- **Changing channels** works on a line with no connection left and on a full server: the next channel starts as soon as the server reports that the last one was left, after a few seconds. A second device over the limit is refused after that time instead of at once.
- **The panel needs much less memory** with many lines and channels.
- **Audit log:** of an address it shows the host, and header values, PINs and keys as `***`, in older entries too. For the **Viewer** role a guide's address is shown the same way.
- **One's own password and two-factor sign-in** are changed under **My Account** only, where the password is asked for. The API answers 409 for one's own account elsewhere.
- **Links in e-mails:** without a domain set up, the panel uses the address the owner signs in with.
- **Mass edit, Replace URL:** a replacement that would leave a channel without a valid address is refused, and nothing is changed.

### Fixed
- **API:** when a request with an `Idempotency-Key` was booked but its answer got lost, the retry no longer charges twice. Changing only the badge, tagline, compare price, "first order only" or "renewals only" of a package is saved.
- **Packages:** a reseller sees the number of its own and its sub-resellers' lines.
- **Lines:** a line named twice in a bulk request is charged once, and a refused change saves nothing at all. Clearing the date in Mass edit no longer breaks the page.
- **Test lines:** deleted and converted ones count towards the daily limit.
- **Unlimited plans** started on the 29th to 31st stay due at the end of the month.
- **Credits:** what the account above takes back no longer counts as passed on, and money a reseller receives is noted in its own currency.
- **Buying credits:** the price shown is for packs the account can buy, and a coupon counts only where the purchase takes it.
- **Coupons:** a fixed amount only applies to credit packs in its own currency.
- **Rewards:** orders in another currency are converted to the main currency; without a rate they earn no reward. The customer sees the balance in the main currency.
- **Storefronts of resellers:** a short period can be sold as soon as the credits for that period are there, a renewal shows the payment methods, prices and links of the shop that renews the line, and credit packs show the currency they are charged in.
- **Shop e-mails:** links and the server address are complete when no public address is set, the customer's name and e-mail are filled in everywhere, who has paid gets no reminder, everybody else gets theirs however many orders are open, and your own text stays in use after a short database interruption.
- **Packages:** a price that cannot be read, such as "1.200,00", is refused instead of saved as 0.
- **Customer area:** signing in to a line that is locked after wrong passwords no longer gets the customer banned. Wrong passwords count for the name however it is typed, also when adding a line, and lock a customer's e-mail sign-in for 5 minutes as the manual says.
- **Sessions** in use for more than 30 days also end on a password change, when the account is disabled and with "sign out everywhere". So does a sign-in that still waits for its second factor. Unlocking an account also clears its wrong two-factor codes.
- **Live:** a backup source that keeps ending no longer keeps the main source from being tried. A channel that only records tries its sources again every 2 minutes instead of waiting up to an hour.
- **Custom channels** return to their schedule and guide after a file that does not play.
- **Custom channels:** two can have the same name, names without Latin letters work, and one that could not be created is no longer left in the list.
- **Custom channels:** a list of more than 5,000 entries is refused with a message instead of cut.
- **Channels:** if saving a new channel stops halfway, saving again finishes it. The order stays right when a player hangs up while its list is being made, and checking a source with a damaged video header ends at once.
- **Lines:** a line's own order of bouquets stays when you save or extend it; a new bouquet comes last.
- **Libraries:** at New Year the categories by year take the new years and keep their place, name and bouquets. The categories you choose when adding a library are saved.
- **Providers:** movies and episodes in the library count as in use.
- **Connections** show the data of catch-up and Minute Delay viewers.
- **Movies:** an old title whose link the provider gave to another movie no longer plays the wrong one, also when its playlist name was never recorded. A match without a poster or description no longer removes those you had.
- **Imports:** names in Cyrillic, Arabic, Greek and other scripts are told apart, older playlists keep their accents, "S01 EP02" and "S01 - E02" are episodes, and "Title (2010) 4K" and "Title [2010]" are read correctly. Titles stored wrongly are repaired. Movies whose long names differ only at the end are both added, a channel whose address moves to another host no longer counts as its old provider's, and playlists with thousands of similar names import much faster.
- **XUI import:** channels keep the order they had within their categories, new episodes join the series where it is now, and all bouquets and sources are read completely.
- **Box portal:** a title is listed in every category it is in, adult categories ask for the PIN, seasons numbered by year open, and sorting by rating puts 10 before 9.5. Live TV shows new and changed channels without restarting the box, and an empty guide or season is answered with an empty list.
- **Apps** show backdrops hosted by the panel.
- **Web player:** **Lock adult categories** is also there on a phone and in the TV guide. A programme that has not started is no longer shown as running, **Now** always returns to now, and a guide that cannot load says so. Full screen uses the iPhone's own player.
- **Status page:** what the team writes about an incident is what customers read, in every language, until it ends. A server that was deleted ends its incident.
- **Notifications:** a warning that becomes critical is reported again, the all-clear also comes after a restart, and an unstable channel is no longer counted every five minutes. The daily message about expiring lines is sent later that day when the panel was off at 9:00, and never twice.
- **Tickets:** a rule that answers new tickets no longer hides them from the team, and e-mailed replies are not lost when the panel stops or its database is away.
- **Maintenance:** a window started early keeps its planned length and can be edited.
- **E-mail protection:** a list that was removed and added again blocks again.
- **Settings:** the name of the portal may have 60 letters in every script.
- **Forms stay open** when a background reload fails, an order you have not saved stays when the list reloads, and pressing Ctrl+S twice no longer creates a channel twice.
- **Installer:** the firewall lets in every port SSH listens on, not only the first. Run again with `--domain`, the running panel takes the domain at once. A server sold with 2 GB of memory, which itself reports a little less, is accepted.
- **Server command:** `iptvos domain` checks the e-mail address. `iptvos doctor` ends with an error when the panel reports a problem marked FAIL, and reads firewall rules for lists, ranges and applications. The check and the firewall list of a load balancer read them the same way.
- **Logs and the support bundle** show only the host of a source address.
- **Newsletter:** an error of the test e-mail is shown, **Unsubscribed** counts each customer once, and "Tried, never bought" leaves out customers who bought.
- **German texts** address the team as "du" and customers as "Sie" throughout.
- **Keyboard:** Escape closes an open list, not the dialog around it.

## [2.0.4] - 2026-12-31

A large round of repairs across lines, streams, movies and series, the TV guide, custom channels, settings and servers.

### Check after the update
- **Time offset of guide sources.** The panel now reads time zones written as "CET", "+02:00" or "Europe/Berlin"; before, it took them for UTC. If you corrected that with **Time offset**, on the source or on single channels, set it back to **None**; otherwise the hours count twice. Affected sources show a notice after their next import.
- **Protection of playlist links** (Settings › Origin protection, Playlist & API) had no effect before. It works now, so the update switches it off once: switch it on again if you want it. Behind Cloudflare it needs Cloudflare mode. What a viewer opened can be opened again for twelve hours after the lifetime, also when the address changes between IPv4 and IPv6.
- **Custom channels with titles on several servers** may restart once when the panel is updated.
- **Update your stream servers.** Channels keep running until then, with the source rules of 2.0.3. Movies from a playlist play from a stream server, and provider proxies are used there, only with the new version. A provider locked to one address must allow the address of the server.
- **Unpaid manual orders close after 7 days** and free their coupon and reward balance. A late payment can still be confirmed.
- **API:** renewing a line without an expiry answers 409 `line_never_expires`. A renewal with a bigger package can cost more than the package price; the new field `charged` names the credits taken. Importing playlists over the API changes the servers, catch-up days and EPG ids of existing channels only with `update_servers`, `update_archive` and `update_epg`.

### Added
- **Movies and series play from their stream servers.** Choose the servers in the import, on a title's page or for many titles at once; none chosen means Main. HLS movies (.m3u8) play too.
- **One page per title** with its links, files, servers, category and bouquets, also for titles TMDB does not know. Edit or remove links, move or delete titles, and use bulk actions for many. A link you edited stays; **Use the playlist's link** brings the old one back. Roles that may not see sources do not get the links.
- **Movies follow their provider.** When a provider changes its host or login, movies and episodes get the new address and keep their metadata, category and servers. Titles the provider removed are marked **No longer listed** and can be filtered and deleted; nothing is deleted by itself. When a provider gives an address to another movie, the old title no longer plays the wrong film: its link is marked **Link belongs to another title**, viewers do not see it, and the next import adds the new one. If the provider only renamed the film, **It is the same title** brings it back. If a list comes with less than half of its entries, only what is missing twice in a row is marked.
- **Change package.** Move a line to another package without extending it; the price is shown first.
- **A bigger package on renewal pays the difference for the time left**, in the panel, for resellers, in the API and in the shop, always shown before confirming. A smaller package gives nothing back.
- **Deliver now** delivers a paid order that failed, exactly once.
- **Import as backup.** Matching playlist entries can be added as backup sources of your existing channels, those of one country only; the bar shows how many were left out.
- **More in Mass edit:** catch-up days, user agent and referer.
- **New problem filters** for channels with a frozen picture, no audio, looping or a low bitrate.
- **Custom channels have their guide**, with the exact length of each file, and say why a title does not play. When a server is away for 30 seconds, another of the channel's servers plays the titles it has.
- **IPTV OS EPG on the EPG page.** Start the free trial there when it is open for your panel, and see the days left. It comes after your own sources unless you give it a lower number.
- **Catch-up in the web player** and in the box portal opened in a browser. The box portal also speaks French and Spanish.
- **Four more setup steps:** domain, e-mail, two-factor sign-in and backups.
- **Integrations say what is wrong.** E-mail, TMDB, proxycheck and Cloudflare show their last use and last error, and Settings › E-mail lists the e-mails that were not sent.
- **Newsletter report** of who did not get a newsletter and why.

### Changed
- **Editing saves only what you changed**, on lines and in the settings. A renewal or another admin's change that arrives meanwhile stays, and leaving with unsaved changes asks first.
- **Importing again keeps your settings.** Servers, catch-up days, EPG ids and links you edited stay unless you choose to replace them. A source from another host does not keep the old one's cookies and headers.
- **Changing sources rarely interrupts a channel.** New backups, a changed user agent, referer, header or proxy leave viewers connected; the new value is used from the next connection to the source. If the source being played is removed or its provider disabled, the channel goes on with the next one left after a short stall. This also holds on servers that relay the channel.
- **Provider settings apply to playback:** its user agent and its proxy are used for its sources, and a disabled provider's sources are not played.
- **Movies count in the connection limit of their provider**, with its extra accounts, and together with the stream servers in the limit of a line.
- **One clear channel status** in the list, the filters, the counters and the editor, with the reason when a channel is down. The dashboard, Servers and Incidents use the same list of problems, and an outage is reported once, with one all-clear. Incidents of deleted channels and disabled providers close.
- **Cloudflare keeps your proxy setting**, and the panel deletes only DNS records it created. Records managed before this version stay at Cloudflare. If Cloudflare refuses to delete a record, the page tells you. A token for some of your zones works too.
- **Failed and missed backups** are reported and made up for. Backups and the copy before an update leave as much free as the database holds (256 MB to 1 GB). Without that room the oldest automatic backups go first, never the newest and never one you made yourself. Also, a backup dated in the future no longer stops the next ones.
- **Address history and provider lock.** Playlist and guide downloads no longer decide a line's internet provider. Guide links follow the allowed addresses and countries of a line only.
- **Lines that never expire stay that way.** Extending one is refused; in bulk they are skipped and counted.
- **Staff rights:** team members reach every list their pages need. Public updates of an incident belong to the support right.
- **Movie and series statistics** are kept for 400 days, like the others.
- **Pages that show no lines and large libraries load faster**, and very large channel lists stay responsive.

### Fixed
- **The import works when more than one stream server exists**; its button was disabled.
- **Movies:** a pause of more than a minute, a source that breaks off, and a provider's own headers no longer end playback. The next movie or episode starts at once on a line with one connection. Posters stored in the panel appear in the apps, series with a new episode move up, and titles in two languages stay two titles. Merged titles keep category and watch positions, and "1917" is no longer read as a movie from 1917.
- **Live:** the web player and the box portal come back after an interruption, and an outage no longer signs viewers out. All ten backup sources are used; before, the tenth was ignored. Returning to the main source waits for a free connection.
- **"Disconnect all devices"** ends running streams on the stream servers too.
- **The PIN lock** covers movies, series and "Continue watching".
- **Viewers who reach the panel over IPv6 and a stream server over IPv4** can play.
- **Catch-up matches the guide**, also at the edge of the archive and in the hour that occurs twice in autumn. Players get up to 7 days of past programmes.
- **TV guide:** an empty, run-out or half file no longer replaces a guide that still has programmes, older encodings are read, more channels find their guide by name and never get the one of another country, a country of an IPTV OS EPG pack that cannot be read keeps its guide, and the guide for players is prepared once and shared.
- **Options without effect are gone** from custom channels: encoding, output resolution and audio language. The servers play the files as they are.
- **Bulk actions** keep only the unfinished lines selected, and say so when the result is not clear.
- **Orders and ledger:** older orders can be loaded, money is added up per currency, and a renewal keeps the prices it was ordered with.
- **Texts in every language** may be as long as in English; the limits count letters. The same holds for the names of providers, categories and bouquets.
- **Tickets:** due times are right on days the clock changes, and the overdue filter works. Short words such as "TV" and translated articles are found in the help search. The history says why an e-mail failed.
- **Webhooks:** a slow address no longer delays the others, and retries use the current address and secret. The reason of a failed backup arrives as text.
- **Newsletter:** it pauses when the mail server is down, has reached its sending limit or refuses everybody, and goes on where it stopped.
- **Password links:** setting a password ends all links sent before it.
- **An interrupted update is finished or taken back.** If the server goes away in the middle, the Updates page offers **Finish the update**, and `sudo iptvos update` does the same. If the new version does not start, the server returns to the previous one. A long database change is waited for.
- **The installer never sets up a new panel over an existing one.** If the disk of the database is not mounted, it stops and changes nothing. A first install that was cut off goes on with the options you gave it, and it waits for Ubuntu's own updates.
- **A failed restore no longer leaves the panel down.** The current panel is kept until the restored one answers. If a step fails, the server puts it back, starts it and names the step and what to do next.
- **An update goes back to the version that really ran**, also when an earlier update was cut off, and it waits at most two hours for database changes. Your own database queries no longer keep it waiting.
- **Room for the dump before an update:** automatic backups on another disk are left alone. An interrupted update of the stream engine is completed by the next one.
- **The installer recognises an unmounted database disk in more cases** and stops instead of creating an empty database.
- **Restoring a backup empties the cache**, so everybody signs in again. A restore, an update and the installer never run at the same time.
- **`iptvos cert renew`** works again and also renews the stream servers' certificates. The database starts again by itself after a crash.
- **Statistics:** a restart of the panel no longer counts every viewer as a new start.

## [2.0.3] - 2026-12-31

### Fixed
- **HTTPS for domains added in the panel, also when it was installed without a domain.** Settings › Domains promised a certificate on the first visit, but the web server only asked for one when the panel had a domain of its own (`iptvos domain`). Domains of resellers and storefronts get theirs too.
- **Cloudflare token with an IP filter.** The panel stored a token that Cloudflare refuses from this server and showed "Connected" with 0 zones. It now tries again over IPv4 when IPv6 is refused, stores only a token that can read zones, and names the address to allow.

## [2.0.2] - 2026-12-29

### Removed
- **BTCPay Server is no longer a payment method.** Take crypto with 11Pay, or use manual payments. The update deletes the stored BTCPay connections and their keys, for the operator and for resellers. A storefront that took BTCPay takes 11Pay instead: **connect 11Pay after the update**, or allow manual payment, or nobody can pay there.
- Paid BTCPay orders stay in the list. The panel no longer checks open ones: look in BTCPay whether the money arrived, then choose **Payment received** or **Cancel order** under Orders. You can delete the panel's webhook and API key in BTCPay afterwards.
- The server command `iptvos btcpay`, and the setup fields and endpoints for BTCPay in the admin API.

### Added
- **Main currency** (Shop › Payments › Currencies): choose the currency your prices are in, EUR by default. Amounts are not converted when you change it, and your own storefronts that sell in the old main currency move along.
- **Exchange rates update by themselves** every 12 or 24 hours, your choice, from [Frankfurter](https://frankfurter.dev). Each currency is Automatic, Manual or Not offered. If you never set up further currencies, they are Automatic after the update and the panel contacts `api.frankfurter.dev`; set them to Manual or Not offered to stop that. Rates you typed stay as they are.
- **Settings › Shop & Payment** leads to the shop, payment and currency settings, which are under Shop.

### Changed
- Exchange rates come from Frankfurter only. The second source is gone; when a fetch fails, the last rates stay in use.

## [2.0.1] - 2026-12-29

### Added
- **Optional 11Pay checkout (Beta)**. Operators and resellers can connect their own 11Pay store and enable it next to BTCPay Server or manual payment. Open orders keep the provider they were started with. Money that arrives late, short or unmatched closes the order with a notice to the seller and never delivers it.
- The integrations overview and the status page include 11Pay. A paused BTCPay Server no longer marks the shop as partly unavailable.
- `iptvos btcpay status|pause|resume` on the panel server reports the open BTCPay orders and stops new ones, for a change to another provider.

## [2.0.0] - 2026-12-23

IPTV OS 2.0.0 is the first public Stable release of the self-hosted panel and streaming engine. Install the core for free on your Ubuntu server and bring your own licensed media.

### Added

- **Install on Ubuntu 24.04 or 26.04 LTS** on amd64 or arm64. The installer detects the server address and starts streaming automatically. Add your domain and HTTPS when ready.
- **Manage live TV and video on demand** with channel groups, a media library and programme guides.
- **Protect provider addresses** with a server relay for remote video files.
- **Organize subscriber access** with bouquets, packages, connection limits and reseller workspaces.
- **Add load balancers** to distribute streams across your servers.
- **Back up the panel and verify signed updates** before rolling out new versions.

Read the [installation guide](https://iptv-os.com/install) and [operator manual](https://docs.iptv-os.com/). Report bugs through [GitHub Issues](https://github.com/IPTVOS/iptvos/issues/new/choose). Use the [private security reporting form](https://github.com/IPTVOS/.github/security/advisories/new) for security concerns.
