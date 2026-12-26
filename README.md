# AI Trading API (Crypto Analysis)

Proyek ini adalah backend API berbasis Go untuk analisis pasar crypto secara otomatis menggunakan kombinasi:

- data market realtime (V1: Indodax; analisis futures V2/V3: Bitget),
- indikator teknikal,
- pattern recognition,
- scoring kuantitatif,
- validasi AI (Claude/GPT) dengan fallback.

Tujuan utamanya adalah menghasilkan sinyal trading yang lebih robust (`LONG`, `SHORT`, `WAIT`) beserta confidence, reasoning, dan level manajemen risiko (entry, stop loss, take profit).

## Gambaran Singkat Arsitektur

Project ini menggunakan arsitektur layer sederhana dan mudah di-scale:

- `main.go`  
  Entry point aplikasi, load config, koneksi database, setup Fiber + middleware.
- `config/`  
  Membaca environment variable dari `.env`.
- `routes/`  
  Registrasi endpoint API dan dependency injection service ke handler.
- `handlers/`  
  HTTP handler untuk endpoint crypto (v1 & v2).
- `services/`  
  Seluruh business logic:
  - market provider Indodax untuk V1 dan Bitget USDT perpetual untuk analisis futures V2/V3,
  - indikator teknikal,
  - pattern analysis,
  - quantitative scoring,
  - AI provider orchestration (Claude primary / GPT fallback atau sebaliknya).
- `database/` + `models/`  
  Koneksi PostgreSQL + schema data history analisis.
- `migrations/`  
  SQL migrasi pelengkap untuk riwayat analisis.

## Alur Analisis (V2)

Untuk endpoint `analyze-v2`, data ticker, candle multi-timeframe, dan funding
rate diambil dari kontrak perpetual USDT Bitget. Timeframe V2 yang didukung:
`15m`, `1h`, `4h`, dan `1d`. Alurnya secara high-level:

1. Ambil ticker realtime + OHLCV (candles).
2. Hitung indikator teknikal.
3. Deteksi pola harga/candlestick.
4. Hitung skor kuantitatif dari gabungan indikator + pattern.
5. Jalankan multi-timeframe analysis (15m, 1h, 4h) untuk confluence.
6. Kirim context ke AI provider:
   - primary sesuai `AI_MODEL`,
   - fallback provider jika primary gagal.
7. Gabungkan hasil quant + AI menjadi sinyal final.
8. Simpan riwayat analisis ke database (async).

Pendekatan ini membuat sistem tetap bisa memberi output walau AI provider sedang unavailable (graceful degradation ke quant signal).

## Fitur Utama

- Endpoint harga realtime (`price`)
- Endpoint candlestick (`klines`)
- Endpoint indikator teknikal (`indicators`)
- Endpoint trending market (`trending`)
- Analisis AI v1 (backward compatible)
- Analisis AI v2 (quant + pattern + MTF + AI validation)
- Penyimpanan history analisis ke PostgreSQL
- Fallback AI provider (Claude <-> GPT)

## Endpoint Penting

Base URL default: `http://localhost:3000`

- `GET /health`
- `GET /api/crypto/price/:symbol`
- `GET /api/crypto/klines/:symbol?timeframe=1h&limit=100`
- `GET /api/crypto/indicators/:symbol?timeframe=1h`
- `GET /api/crypto/trending?limit=20`
- `GET /api/crypto/analyze/:symbol?timeframe=1h` (v1)
- `GET /api/crypto/analyze-v2/:symbol?timeframe=1h` (v2)
- `GET /api/crypto/history/:symbol?limit=20`

Endpoint V1 dan market legacy memakai pasangan berbasis IDR (mis. `BTCIDR`,
`ETHIDR`). Untuk analisis V2/V3 gunakan simbol futures Bitget berbasis USDT
(mis. `BTCUSDT`, `IDOLUSDT`).
Contoh endpoint V2: `GET /api/analyze-v2/IDOLUSDT?timeframe=1h`; simbol harus
merupakan kontrak perpetual USDT aktif di Bitget.

## Konfigurasi Environment

Buat file `.env` di root project dan isi minimal:

```env
PORT=3000

# Database (wajib)
DATABASE_URL=postgres://USER:PASSWORD@HOST:PORT/DBNAME?sslmode=require

# AI (GPT saja)
AI_MODEL=gpt
OPENAI_API_KEY=your_openai_key
OPENAI_MODEL=gpt-4o

# Optional tuning untuk Indodax service
INDODAX_HTTP_TIMEOUT_SEC=45
# INDODAX_USDT_IDR=16500
```

Catatan penting:

- `DATABASE_URL` wajib terisi, jika tidak aplikasi akan stop saat boot.
- `AI_MODEL=gpt` menjadikan GPT provider tunggal; Claude tidak akan dipanggil, termasuk saat permintaan GPT gagal.
- `OPENAI_API_KEY` wajib tersedia agar fitur analisis GPT berfungsi.

## Cara Menjalankan

### 1) Install dependency

```bash
go mod tidy
```

Atau via Makefile:

```bash
make install
```

### 2) Jalankan server

```bash
make run
```

Untuk mode development (hot reload):

```bash
make dev
```

Server akan aktif di:

`http://localhost:3000`

## Saran Pengembangan Lanjutan

- Tambahkan autentikasi + rate limiting untuk endpoint publik.
- Tambahkan test otomatis (unit test service + integration test handler).
- Tambahkan observability (structured logging, metrics, tracing).
- Pisahkan strategi sinyal ke modul policy terpisah agar lebih mudah tuning.
- Dokumentasikan kontrak response API dalam format OpenAPI/Swagger.

---

Jika kamu mau, saya bisa lanjutkan step berikutnya: buatkan `API_REFERENCE.md` khusus dokumentasi request/response JSON per endpoint supaya siap dipakai frontend atau integrasi bot.

## Futures API V3 (opt-in)

Implementasi Bitget USDT perpetual tersedia melalui API v3 yang terpisah dari
v1/v2. Default `ANALYSIS_V3_ENABLED=false`. Lihat [panduan API v3](API_V3.md)
untuk migrasi snapshot, aktivasi, kontrak response, aturan analisis, dan pengujian.

## Bitget futures execution (opt-in)

Executor Bitget mengirim order USDT perpetual melalui
`POST /api/crypto/scan-opportunities-v3/execute` atau
`POST /api/crypto/analyze-v3/:symbol/execute`. Endpoint analisis dan scan
`GET` tetap read-only dan tidak membuka posisi. Sinyal LONG dari
`/analyze` atau `/analyze-v2` juga tidak dieksekusi. Lindungi endpoint
execution dengan token bearer rahasia dan panggil hanya dari scheduler
tepercaya. Aktifkan hanya satu mode: demo atau live.

Mode demo memakai header `paptrading=1` dan kredensial
`BITGET_DEMO_API_KEY` / `BITGET_DEMO_API_SECRET` / `BITGET_DEMO_PASSPHRASE`.
Mode live memakai dana asli, kredensial `BITGET_API_KEY` / `BITGET_API_SECRET` /
`BITGET_PASSPHRASE`, dan tidak mengirim header demo. Jangan memakai ulang API
key demo untuk live.

Sebelum mengaktifkan:

1. Jalankan `go run . db-migrate` agar tabel `bitget_executions` tersedia.
2. Buat API key Bitget dengan izin futures orders serta posisi/leverage, tanpa
   izin penarikan. Untuk demo, buat key di mode demo.
3. Isi kredensial mode yang dipilih serta `BITGET_AUTOMATION_TOKEN` (acak,
   minimal 32 karakter) di secret environment server. Jangan commit kredensial.
4. Set `ANALYSIS_V3_ENABLED=true`, lalu salah satu:
   `BITGET_TESTNET_AUTO_TRADE=true` atau `BITGET_LIVE_AUTO_TRADE=true`.
   Batas awal: 10% ekuitas USDT per posisi, rugi harian 25 USDT, leverage isolated
   maksimum 15x, dan maksimum dua posisi. Batas risiko harian juga menghitung
   risiko posisi terbuka sampai stop-loss; posisi terbuka tanpa stop-loss
   atau mode posisi yang tidak terdeteksi menghentikan pembukaan trade baru.
5. Untuk live, mulai dari risiko kecil dan verifikasi order serta SL/TP di akun
   Bitget. Executor mengeksekusi kandidat `signal_strength > 56` yang punya arah
   LONG/SHORT dan rencana trade. AI `insufficient_data` atau tidak tersedia
   tidak menahan order; penolakan AI eksplisit tetap menahan. Executor menolak
   selisih harga di atas 0,5%, quote eksekusi basi, scan yang tidak menyelesaikan
   satu simbol pun, data saldo/posisi/PnL yang tidak lengkap, dan order duplikat.
   Setelah order terkirim, fill dicek ulang beberapa kali. Executor memasang SL
   untuk seluruh posisi, lalu TP bertahap di `targets[0]`, `targets[1]`, dan
   `targets[2]` dengan ukuran yang dibagi sesuai langkah kontrak. Jika fill
   sesuai rencana tetapi proteksi belum terlihat, SL dan TP bertahap dipasang
   dan posisi dibiarkan terbuka. Posisi ditutup hanya jika sisi atau ukuran
   fill tidak sesuai, atau jika SL/TP gagal dipasang. Jika pembacaan posisi
   gagal sementara, status dicatat `unknown` tanpa menutup fill yang sudah
   terkirim. Jika hasil submit tidak pasti, catatannya tetap terkunci agar scan
   berikutnya tidak mengulang order otomatis. Jika ukuran hasil risiko masih di
   bawah minimum notional exchange, ukuran dinaikkan ke minimum itu selama sisa
   batas rugi harian dan margin masih cukup. Perhitungan sizing menyisihkan
   cadangan fee round-trip estimasi 0,2%; fee/slippage aktual dapat berbeda.

Panggilan endpoint (token harus dikirim sebagai header, bukan query string):

```http
POST /api/crypto/scan-opportunities-v3/execute?timeframe=1h&universe=gainer&universe_limit=40&top=10&min_strength=57
Authorization: Bearer <BITGET_AUTOMATION_TOKEN>

POST /api/crypto/analyze-v3/BTCUSDT/execute?timeframe=1h
Authorization: Bearer <BITGET_AUTOMATION_TOKEN>
```

## Deployment Dokploy

Lihat [DOKPLOY.md](DOKPLOY.md) untuk memakai PostgreSQL di VPS, konfigurasi Docker, cek koneksi, dan migrasi schema. Template environment tersedia di [.env.example](.env.example).
