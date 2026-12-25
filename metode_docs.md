# Metode, Teknik, dan Cara Kalkulasi Analisis Signal

## 1. Metode Analisis yang Digunakan

Project ini menggunakan 6 metode utama:

### 1. Technical Indicators
Indikator teknikal yang digunakan meliputi:

- SMA20, SMA50
- EMA9, EMA21
- RSI14
- MACD `(12,26,9)` beserta histogram
- Bollinger Bands `(20, 2)`
- ATR14
- Stochastic RSI
- Williams %R
- VWAP
- OBV
- ADX14
- Funding Rate Binance Futures

### 2. Candlestick Pattern Recognition
Pola candlestick yang dideteksi meliputi:

- Doji
- Hammer
- Inverted Hammer
- Shooting Star
- Bullish Engulfing
- Bearish Engulfing
- Morning Star
- Evening Star

### 3. Support/Resistance dan Price Structure
Analisis struktur harga yang digunakan meliputi:

- Local minima dan local maxima
- Clustering level harga
- Pivot points
- Fibonacci retracement

### 4. Divergence Detection
Divergence yang dianalisis meliputi:

- RSI divergence
- MACD histogram divergence

### 5. Quantitative Scoring
Semua indikator dan pattern diubah menjadi skor numerik dalam rentang `0-100`.

### 6. AI Validation dan Multi-Timeframe Confluence
AI tidak membangun analisis dari nol, tetapi lebih berperan untuk memvalidasi hasil quantitative scoring.

Timeframe yang dicek:

- `15m`
- `1h`
- `4h`
- `1d`

## 2. Teknik yang Digunakan

### A. Trend Analysis
Trend ditentukan dari alignment moving average dan MACD:

- `EMA9 > EMA21` dan harga berada di atas EMA menunjukkan bullish jangka pendek
- `SMA20 > SMA50` dan harga berada di atas SMA menunjukkan bullish jangka menengah
- `MACD > Signal` dan histogram positif menunjukkan momentum trend yang menguat

### B. Market Regime Detection
Project ini membagi kondisi market menjadi:

- `TRENDING` jika `ADX > 25`
- `RANGING` jika `ADX < 20`
- `TRANSITION` untuk kondisi di antara keduanya

Hal ini penting karena bobot scoring berubah sesuai regime. Saat market trending, indikator trend lebih dipercaya. Saat market ranging, oscillator seperti RSI dan StochRSI lebih dipercaya.

Contoh implementasi di `quantitative_service.go`:

```go
// Deteksi market regime dari ADX
regime := "TRANSITION"
if ind.ADX > 25 {
    regime = "TRENDING"
} else if ind.ADX > 0 && ind.ADX < 20 {
    regime = "RANGING"
}

// Sesuaikan bobot berdasarkan regime
switch regime {
case "TRENDING":
    if trendBase >= 20 {
        trendBase += 2
    }
    momentumBase = int(float64(momentumBase) * 0.92)
case "RANGING":
    trendBase = int(float64(trendBase) * 0.75)
    momentumBase = int(float64(momentumBase) * 1.15)
}
```

### C. Momentum Analysis
Momentum dianalisis menggunakan:

- RSI
- StochRSI `%K` vs `%D`
- Williams %R

Pendekatannya bukan hanya melihat kondisi overbought atau oversold, tetapi juga menilai apakah momentum masih sehat, mulai melemah, atau berpotensi reversal.

### D. Volatility Filtering
Volatilitas digunakan untuk menilai apakah entry layak dilakukan:

- `ATR / price` untuk melihat seberapa besar pergerakan market
- Lebar Bollinger Bands untuk mendeteksi squeeze atau market yang choppy

### E. Pattern Confirmation
Candlestick pattern digunakan sebagai konfirmasi tambahan, bukan sebagai penentu tunggal.

### F. Multi-Timeframe Confluence
Signal utama dibandingkan dengan timeframe lain:

- `15m`, `1h`, dan `4h` digunakan untuk voting confluence
- `1d` digunakan sebagai macro filter atau `daily_bias`

Jika banyak timeframe searah, confidence akan naik. Jika lemah atau saling bertentangan, confidence akan turun.

### G. Risk Gating
Walaupun signal terlihat bagus, project tetap bisa memaksa hasil akhir menjadi `WAIT` jika:

- volume terlalu rendah
- ATR terlalu tinggi atau terlalu rendah
- risk-reward terlalu buruk

## 3. Cara Kalkulasi

### A. Indikator Teknikal
Di `IndicatorService`, formula yang digunakan cukup standar.

Contoh implementasi di `indicator_service.go`:

```go
// SMA 20 & 50
result.SMA20 = s.SMA(closes, 20)
result.SMA50 = s.SMA(closes, 50)

// RSI 14
rsi, err := s.RSI(closes, 14)

// MACD (12, 26, 9)
macd, signal, hist, err := s.MACD(closes, 12, 26, 9)

// Bollinger Bands (20, 2)
upper, middle, lower, err := s.BollingerBands(closes, 20, 2)

// EMA 9 & 21
ema9slice, err := s.EMASlice(closes, 9)
ema21slice, err := s.EMASlice(closes, 21)

// ATR 14
result.ATR = s.ATR(highs, lows, closes, 14)

// Stochastic RSI
k14, d14 := s.StochRSI(rsiSlice, 14, 3, 3)

// Williams %R
result.WilliamsR = s.WilliamsR(highs, lows, closes, 14)

// VWAP
result.VWAP = s.VWAP(highs, lows, closes, volumes)

// OBV
result.OBV = s.OBV(closes, volumes)

// ADX 14
result.ADX = s.ADX(highs, lows, closes, 14)
```

Formula utamanya adalah sebagai berikut:

#### SMA
`SMA = rata-rata N close terakhir`

#### EMA
`EMA_t = Price_t * k + EMA_(t-1) * (1-k)`

dengan:

`k = 2 / (period + 1)`

#### RSI (Wilder Smoothing)
Langkah perhitungan:

- hitung `avgGain`
- hitung `avgLoss`
- hitung `RS = avgGain / avgLoss`
- hitung `RSI = 100 - (100 / (1 + RS))`

#### MACD
- `MACD Line = EMA12 - EMA26`
- `Signal Line = EMA9 dari MACD`
- `Histogram = MACD - Signal`

#### Bollinger Bands
- `Middle = SMA20`
- `Upper = SMA20 + 2 * stddev`
- `Lower = SMA20 - 2 * stddev`

#### ATR
- `TR = max(high - low, |high - prevClose|, |low - prevClose|)`
- ATR dihitung menggunakan smoothing Wilder

#### StochRSI
- menggunakan RSI slice
- `%K = posisi RSI saat ini terhadap min-max RSI window`
- `%D = smoothing dari %K`

#### Williams %R
`((HighestHigh - Close) / (HighestHigh - LowestLow)) * -100`

#### VWAP
`sum(typicalPrice * volume) / sum(volume)`

dengan:

`typicalPrice = (high + low + close) / 3`

#### OBV
- jika close naik: volume ditambahkan
- jika close turun: volume dikurangkan

#### ADX
Menghitung:

- `+DM`
- `-DM`
- `TR`
- `DI`
- `DX`
- lalu dilakukan smoothing menjadi `ADX`

Catatan penting:
Pada komentar kode dijelaskan bahwa provider market tertentu tidak selalu menyediakan volume per candle. Karena itu:

- `VWAP` bisa fallback ke close terakhir
- `OBV` bisa menjadi netral atau `0`

### B. Pattern dan Price Structure
`PatternService` menghitung beberapa teknik sekaligus.

Contoh implementasi di `pattern_service.go`:

```go
// Deteksi pola candlestick dari 3 candle terakhir
s.detectPatterns(result, klines, minRange)

// Support & Resistance dari 50 candle terakhir
recent := klines[n-lookback:]
s.findSupportResistance(result, recent, currentPrice)

// Pivot Points
s.calcPivotPoints(result, last)

// Fibonacci dari swing high/low
s.calcFibonacci(result, recent)

// Divergence detection
s.detectDivergence(result, klines)
```

Penjelasan kalkulasinya:

#### Candlestick
- `Doji`: body < 10% dari range
- `Hammer`: lower shadow >= 2x body, upper shadow <= 0.5x body
- `Bullish Engulfing`: body candle bullish menelan body candle bearish sebelumnya
- `Morning Star`, `Evening Star`, dan pola lainnya menggunakan logika candle multi-bar

#### Support/Resistance
- mencari local minima sebagai support
- mencari local maxima sebagai resistance
- melakukan cluster pada level yang berdekatan dengan toleransi `0.5%`
- mengambil 3 level terdekat dari harga sekarang

#### Pivot Point Klasik
- `PP = (H + L + C) / 3`
- `R1 = 2 * PP - L`
- `R2 = PP + (H - L)`
- `S1 = 2 * PP - H`
- `S2 = PP - (H - L)`

#### Fibonacci Retracement
- mengambil `swingHigh` dan `swingLow`
- menghitung level `23.6%`, `38.2%`, `50%`, `61.8%`, dan `78.6%`

#### Divergence
- bullish divergence: harga membuat `lower low`, RSI atau MACD histogram membuat `higher low`
- bearish divergence: harga membuat `higher high`, RSI atau MACD histogram membuat `lower high`

### C. Quantitative Scoring `0-100`
Ini adalah inti kalkulasi signal numerik di project.

Komposisi skor:

- `TrendScore`: `0-30`
- `MomentumScore`: `0-25`
- `VolumeScore`: `0-20`
- `VolatilityScore`: `0-15`
- `PatternScore`: `0-10`

Total maksimum adalah `100`.

Contoh implementasi di `quantitative_service.go`:

```go
total := result.TrendScore + result.MomentumScore + result.VolumeScore +
    result.VolatilityScore + result.PatternScore

if total > 100 {
    total = 100
}

if total > 65 && result.TrendScore >= 15 {
    result.Signal = "LONG"
} else if total < 35 && result.TrendScore <= 8 {
    result.Signal = "SHORT"
} else {
    result.Signal = "WAIT"
}
```

#### 1. TrendScore `0-30`
Terdiri dari:

- EMA alignment `0-10`
- SMA alignment `0-10`
- MACD direction `0-10`

Contoh:
- `harga > EMA9 > EMA21 = 10`
- `harga > SMA20 > SMA50 = 10`
- `MACD histogram positif + MACD > signal = 10`

#### 2. MomentumScore `0-25`
Terdiri dari:

- RSI zone `0-10`
- StochRSI `0-10`
- Williams %R `0-5`

Contoh logika:
- `RSI 55-70` = momentum bullish sehat
- `StochRSI %K > %D` dan belum overbought = bagus
- `Williams %R` di area `-20` sampai `-50` dianggap momentum bullish yang lebih sehat

#### 3. VolumeScore `0-20`
Terdiri dari:

- OBV direction `0-12`
- price vs VWAP `0-8`

Jika data volume tidak tersedia, sistem langsung memberi skor netral `10`.

#### 4. VolatilityScore `0-15`
Terdiri dari:

- ATR% terhadap harga atau `BB middle` `0-8`
- lebar Bollinger Band `0-7`

Logikanya:
- volatilitas terlalu besar = risiko tinggi
- squeeze Bollinger = peluang breakout

#### 5. PatternScore `0-10`
Nilai dasarnya netral, yaitu `5`, lalu disesuaikan berdasarkan:

- pattern bullish kuat memberi nilai tambah
- pattern bearish kuat bisa menurunkan skor
- divergence bullish memberi bonus
- divergence bearish memberi penalti

### D. Final Signal: Quant + AI + MTF
Setelah quant score keluar, project belum langsung mengambil keputusan akhir. Hasilnya masih digabung dengan AI dan MTF.

Contoh implementasi di `crypto_handler.go`:

```go
func computeFinalSignal(quant *models.QuantScore, ai *models.AIAnalysisResult, mtf models.MTFAnalysis) (string, int) {
    finalConfidence := int(float64(quant.Total)*0.6 + float64(ai.Confidence)*0.4)

    if ai.Signal == quant.Signal {
        finalSignal = quant.Signal
    } else if ai.Confidence < 60 || ai.Model == "unavailable" {
        finalSignal = quant.Signal
    } else {
        finalSignal = "WAIT"
        finalConfidence = finalConfidence / 2
    }

    if mtf.ConfluenceCount <= 1 && finalConfidence > 60 {
        finalConfidence = 60
    }

    // daily bias bisa memberi boost atau penalti
}
```

Rumus dasarnya:

`final_confidence = quant_total * 0.6 + ai_confidence * 0.4`

Kemudian:

- jika AI dan quant setuju, gunakan signal tersebut
- jika AI bertentangan tetapi confidence AI rendah, tetap gunakan signal quant
- jika AI bertentangan dan confidence AI tinggi, ubah hasil menjadi `WAIT`
- jika confluence MTF lemah, confidence dibatasi
- jika daily bias searah, confidence bisa sedikit naik
- jika daily bias berlawanan, confidence bisa turun

### E. Risk Gate dan Penalty
Setelah final signal keluar, masih ada lapisan keamanan tambahan.

Contoh implementasi di `crypto_handler.go`:

```go
func passesRiskGate(signal string, ai *models.AIAnalysisResult, ind *models.IndicatorResult, price, volume float64) (bool, string) {
    if volume > 0 && volume < 250000 {
        return false, "volume rendah (<$250k)"
    }
    if ind != nil && price > 0 && ind.ATR > 0 {
        atrPct := (ind.ATR / price) * 100
        if atrPct > 4.5 {
            return false, "volatilitas terlalu tinggi (ATR>4.5%)"
        }
        if atrPct < 0.1 {
            return false, "volatilitas terlalu rendah (ATR<0.1%)"
        }
    }
    rr := extractRiskReward(ai, signal)
    if rr > 0 && rr < 1.3 {
        return false, "risk-reward < 1.3"
    }
    return true, ""
}
```

Artinya, signal bisa dipaksa menjadi `WAIT` jika:

- volume 24 jam terlalu kecil
- ATR terlalu ekstrem
- risk/reward terlalu buruk

Selain itu, ada juga:

- `data quality penalty`: confidence dikurangi jika kualitas volume per candle lemah atau tidak tersedia
- `historical calibration`: confidence disesuaikan berdasarkan win rate historis signal sejenis selama 30 hari terakhir

### F. Evaluasi Performa Signal Historis
Project ini memiliki feedback loop untuk mengevaluasi hasil signal yang sudah dibuat sebelumnya.

Label hasil evaluasi:

- `WIN`
- `LOSS`
- `NEUTRAL`

Dasar label utamanya memakai return 4 jam:

- `WIN` jika oriented return `>= 0.35%`
- `LOSS` jika oriented return `<= -0.35%`
- selain itu `NEUTRAL`

Untuk signal `SHORT`, return dibalik orientasinya agar profit short tetap dihitung positif.

Hasil evaluasi ini digunakan untuk:

- endpoint `label-outcomes`
- endpoint `performance`
- kalibrasi confidence di analisis berikutnya

## 4. Ringkasan

Secara ringkas, sistem signal di project ini menggunakan:

- indikator trend: SMA, EMA, MACD, ADX
- indikator momentum: RSI, StochRSI, Williams %R
- indikator volume/flow: VWAP, OBV, funding rate
- indikator volatilitas: ATR, Bollinger Bands
- price action/pattern: candlestick, support-resistance, pivot, Fibonacci
- divergence analysis: RSI dan MACD histogram
- quantitative scoring: bobot total `100`
- MTF confluence: `15m`, `1h`, `4h`, `1d`
- AI validation: Claude/GPT untuk memvalidasi, bukan menggantikan quant
- risk filter: volume, ATR, risk-reward
- historical calibration: confidence disesuaikan berdasarkan performa historis