package api

// Every server-rendered page — the Eurovision browse pages, the /create wizard,
// the organizer panel with its PIN and delete pages, the /me dashboard — starts
// its <body> with the same compact header: the brand as a link back to the SPA
// at /. The API server serves index.html itself, so a root-relative href works
// on the domain root and behind the reverse proxy alike.
//
// The style is part of panelStyle, which every page but me.go already embeds;
// me.go appends siteHeaderStyle to its own block.
const siteHeaderStyle = `
  /* The site header. The brand keeps the plain header look (no link colour,
     no underline) and takes the accent colour only on hover and focus. */
  .site-header { display: flex; align-items: baseline; gap: .5rem;
                 margin: -.4rem 0 1rem; padding-bottom: .5rem;
                 border-bottom: 1px solid #2c2c44; }
  .site-header .brand { color: #c3c3dd; text-decoration: none;
                        font-weight: 600; font-size: .95rem; }
  .site-header .brand:hover, .site-header .brand:focus-visible { color: #ffd76e; }
`

// siteHeader is the markup of that header; the aria-label gives the brand link
// a Polish accessible name, matching the SPA's own brand link.
const siteHeader = `<header class="site-header">
  <a class="brand" href="/" aria-label="Easy Voting — strona główna">← Easy Voting</a>
</header>`
