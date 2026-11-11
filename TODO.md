# TODO

## UI

- [ ] Keep search state across navigation. SearchView keeps filters, tags and
  offset in local state, RouterView has no KeepAlive and the router has no
  scrollBehavior, so Search -> song -> Back resets everything. Mirror the
  filters into the URL query (router.replace, inside the existing 250 ms
  debounce), read them back on mount, add scrollBehavior with savedPosition.
  Files: web/src/views/SearchView.vue, web/src/main.js.
