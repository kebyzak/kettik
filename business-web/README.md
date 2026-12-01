# kettik business

The venues' cabinet: venues, fields, tariffs and the day calendar with manual bookings. React + TypeScript on Vite, Russian only for now.

```sh
npm install
npm run dev     # http://localhost:5173/business/, proxies /auth and /biz to the API on :8080
npm run build   # dist/, served by Caddy under /business/
```

A person signs in with the email code; with no business yet, they fill in a form and become its owner (backend/README.md, Business).
