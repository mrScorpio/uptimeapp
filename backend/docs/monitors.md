# Monitors API

Monitor endpoints require an access token in the `Authorization: Bearer <token>` header.

## Create a monitor

`POST /api/v1/monitors`

```json
{
  "url": "https://example.com",
  "interval_seconds": 60
}
```

The URL must use HTTP or HTTPS. The interval must be between 10 and 86,400 seconds. A successful request returns `201 Created` and the saved monitor. The backend immediately checks the URL with GET, then repeats the check at the configured interval. Only HTTP `200` is considered available.

## List monitors

`GET /api/v1/monitors` returns the authenticated user's monitors, newest first, including the latest check result when available.

## Check history

`GET /api/v1/monitors/{id}/checks` returns the authenticated user's check results from the last 24 hours, ordered oldest first. Full history is retained in the database.
