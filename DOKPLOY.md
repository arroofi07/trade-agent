# PostgreSQL di VPS Dokploy

Seluruh storage aplikasi (history v1/v2, outcome sinyal, snapshot scan, dan snapshot v3) menggunakan satu `DATABASE_URL`. Tidak membutuhkan Supabase API, bucket, atau volume data pada container API. Volume persisten dan backup berada di service PostgreSQL Anda.

## 1. Pilih database tujuan

Gunakan database PostgreSQL **untuk aplikasi ini**, bukan database internal yang menyimpan konfigurasi Dokploy. Jika service Anda ternyata MySQL, konfigurasi ini belum cocok: driver dan model project menggunakan PostgreSQL/JSONB.

Jika API dijalankan di Dokploy yang sama, salin **Internal Connection URL** dari service database dan pastikan API serta database tergabung pada network yang sama. Host adalah nama service database, bukan `localhost`. Jika domain menggunakan Traefik, pertahankan network yang diperlukan Traefik juga. Lihat [koneksi database Dokploy](https://docs.dokploy.com/docs/core/databases/connection) dan [network Dokploy](https://docs.dokploy.com/docs/core/networks).

Untuk API yang tetap berjalan di komputer lokal, hostname internal Dokploy tidak bisa digunakan langsung. Gunakan akses eksternal yang dikonfigurasi pada server atau tunnel/VPN; host dan port harus dapat dijangkau dari komputer tersebut. Sesuaikan TLS dengan server. Jangan menonaktifkan TLS untuk koneksi publik.

## 2. Environment aplikasi

Isi melalui Environment aplikasi Dokploy, atau `.env` untuk menjalankan lokal. Jangan menimpa `.env` yang sudah berisi API key. Template tersedia di `.env.example`.

```env
DATABASE_URL=postgres://USER:URL_ENCODED_PASSWORD@SERVICE:5432/DBNAME?sslmode=disable
DB_AUTO_MIGRATE=false
DB_MAX_OPEN_CONNS=10
DB_MAX_IDLE_CONNS=5
DB_CONN_MAX_LIFETIME=30m
DB_CONN_MAX_IDLE_TIME=5m
DB_CONNECT_TIMEOUT=10s
DB_SIMPLE_PROTOCOL=true
PORT=3000
```

Contoh `sslmode=disable` hanya untuk PostgreSQL tanpa TLS di network privat. Ikuti konfigurasi TLS database sebenarnya (misalnya `verify-full` beserta CA yang sesuai). Password dengan karakter khusus harus di-URL-encode. Simpan API key AI yang sudah digunakan sebagai environment runtime, bukan build argument.

Pool dihitung per replika: 3 replika dengan `DB_MAX_OPEN_CONNS=10` bisa menggunakan 30 koneksi. Sisakan kapasitas untuk administrasi dan layanan lain.

## 3. Build dan siapkan schema

Di aplikasi Dokploy, pilih build type **Dockerfile**, path `Dockerfile` pada root repository, dan port domain/container **3000**. Docker image tidak menyertakan `.env` dan berjalan dengan user non-root.

Sebelum mengaktifkan traffic, jalankan binary image yang sama dengan environment dan network database tersebut:

```sh
/app/api-trade db-check
/app/api-trade db-migrate
```

Gunakan terminal container atau task sementara dari image yang sama di Dokploy. Dari source lokal, padanannya:

```sh
go run . db-check
go run . db-migrate
```

`db-check` hanya membuka koneksi dan ping; tidak menulis schema/data. `db-migrate` menjalankan GORM AutoMigrate untuk seluruh model aplikasi, termasuk v3, dalam transaksi dengan advisory lock. Database dan user harus sudah ada; user migrasi memerlukan hak DDL. Untuk database berisi data, buat backup dan tinjau perubahan schema sebelum menjalankan migrasi. File SQL historis di `migrations/` tidak perlu dijalankan ulang bersama command ini.

Setelah migrasi selesai, jalankan command default `serve`. `DB_AUTO_MIGRATE=false` mencegah perubahan schema setiap startup. Jika variabel tidak diisi, perilaku lama tetap berlaku: auto-migrate model legacy, tidak termasuk v3. Untuk memakai endpoint v3, set `ANALYSIS_V3_ENABLED=true` setelah migrasi.

## 4. Verifikasi

- `GET /health`: proses API hidup, kontrak endpoint lama tetap sama.
- `GET /ready`: menguji koneksi PostgreSQL; HTTP 200 jika tersambung, 503 jika tidak tersedia. Ini tidak memverifikasi kelengkapan schema; tetap jalankan `db-migrate`.
- Setelah melakukan analisis atau menyimpan scan, periksa history/snapshot di database tujuan. Command cek koneksi saja tidak membuktikan operasi penyimpanan berhasil.

Mengganti `DATABASE_URL` **tidak memindahkan data lama**. Jika history lama perlu dibawa dari database sebelumnya, lakukan backup/restore terpisah sebelum memindahkan traffic. Jangan biarkan dua deployment menulis ke database berbeda jika Anda mengharapkan satu history bersama.

Alamat service dan kredensial VPS belum disimpan dalam repository. Koneksi aktual harus diverifikasi setelah `DATABASE_URL` tujuan diisi.
