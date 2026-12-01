# ESC reference data

The snapshot `cmd/escimport` reads, committed so a fresh clone can populate the
ESC tables (`esc_countries`, `esc_contests`, `esc_entries`, `esc_votes` —
migration `000002_esc`) without downloading anything. The files are data, not
code: they are copied byte-for-byte from the sources below and must stay that
way — the importer's own cleaning steps expect the exports exactly as they were
published (see the quirk table in [../README.md](../README.md)).

| File | Size | Source | Covers |
|------|------|--------|--------|
| `esc_hosts_cc.csv` | 695 B | Spijkervet `eurovision-dataset` export | the country codes and English names |
| `esc_hosts.csv` | 1.7 kB | Spijkervet `eurovision-dataset` export | year, host country, host city — 1956–2026 |
| `contestants.csv` | 2.3 MB | Spijkervet `eurovision-dataset` export | every entry and its result — 1956–2023 |
| `votes.csv` | 1.5 MB | Spijkervet `eurovision-dataset` export | country-to-country points — 1956–2023 |
| `senior.json` | 22 MB | EurovisionAPI `dataset` release `2026.6` | 1956–2026, authoritative from 2023 on |

## Where the CSVs come from

The four CSVs are the [Spijkervet `eurovision-dataset`](https://github.com/Spijkervet/eurovision-dataset)
export, scraped from EurovisionWorld and covering 1956–2023. It is published
under **CC-BY 4.0**, zenodo DOI [10.5281/zenodo.10088892](https://doi.org/10.5281/zenodo.10088892).
The files are the snapshot as the maintainer's `esc_data` project had it, so the
appended notebook debug lines at the end of `contestants.csv` are still there —
the importer's junk filter drops them (records whose `year` cell is not
`^\d{4}$` are skipped).

## Where `senior.json` comes from

`senior.json` is the [EurovisionAPI dataset](https://github.com/EurovisionAPI/dataset)
release `2026.6`. It has **no formal license**; it aggregates ESC Home and
EurovisionWorld into one JSON array of editions. It carries the 2023 refresh
(the semi-finals both CSVs lack) and the 2024–2026 editions the CSV export never
had — with `-data`, both sources are imported and the JSON replaces 2023 onward
wholesale. The dataset's optional `countries.json` (its id → English name table)
is **not** bundled: it is only consulted for a country the database does not
know yet, so the importer logs one warning about the missing file and proceeds.

Snapshot taken **2026-11-30**.

## Import

```sh
cd backend
go run ./cmd/escimport -db "$DATABASE_URL" -data ./escdata -escapi ./escdata/senior.json
```

Expect 53 countries, 71 contests, 1828 entries, 56337 votes, 0 point mismatches
(1461 entries verified) and `import verified` at the end. The run is idempotent,
so re-running it against the same snapshot is safe. To import a newer export
instead, point the flags at your own directory and JSON file.
