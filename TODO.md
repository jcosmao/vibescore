# TODO

## UI

- [ ] Keep search state across navigation. SearchView keeps filters, tags and
  offset in local state, RouterView has no KeepAlive and the router has no
  scrollBehavior, so Search -> song -> Back resets everything. Mirror the
  filters into the URL query (router.replace, inside the existing 250 ms
  debounce), read them back on mount, add scrollBehavior with savedPosition.
  Files: web/src/views/SearchView.vue, web/src/main.js.
- [x] Sort direction arrow on the sortable search columns.
- [x] Highlight the song loaded in the player in the search list.
- [x] Back on the song page falls back to / when there is no in-app history.
- [ ] Keyboard shortcut help: `?` opens a panel listing Space, arrows, Home, M;
  `/` focuses the search box.
- [ ] Skeleton rows instead of the plain "Loading..." / "Converting song..." text.
- [ ] Replace the Unicode glyphs (stars, backing check/note, warning sign) with
  SVG icons matching the rest of the UI.
- [ ] One UI language: the setup preview banner in SongView is French, the rest
  is English.
- [ ] Empty starred list: short explanation of how to star a song and a button
  to Search instead of "No starred songs yet.".
