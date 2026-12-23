// toplu-yukle: T5 testi ve M1 ölçümü için çok sayıda kaydı hızlıca üretmektedir (Üye 2).
//
// Çalıştırınız:
//
//	toplu-yukle -n 1000000 -veri /m1/dugum-1
//
// NEDEN Kaydet KULLANILMIYOR? Kaydet her kayıtta iki fsync yapar. M2 ölçümünde bir
// kayıt ~18 ms sürdü; 1.000.000 kayıt yaklaşık 5 saat ederdi. Burada kayıtlar
// aynı dosya biçiminde (ödev metni 5.1) büyük parçalar hâlinde yazılır, fsync her
// dosya için bir kez, en sonda yapılır. Yarıda kesilirse klasör silinip baştan
// üretilir; bu dosyalar için kimseye OK sözü verilmemiştir.
//
// Dosyalar yazıldıktan sonra AcDiskDepo ile açılıp doğrulanır: CRC'ler, id'ler ve
// kayıt sayısı düğümün kendi kurtarma koduyla denetlenmiş olur.
package main

import (
	"bufio"           // NewWriterSize
	"encoding/binary" // LittleEndian
	"flag"            // Int, String, Parse
	"fmt"             // Printf, Sprintf
	"hash/crc32"      // ChecksumIEEE
	"log"             // Fatal
	"math"            // Sqrt
	"math/rand/v2"    // New, NewPCG
	"os"              // MkdirAll, OpenFile
	"path/filepath"   // Join
	"time"            // Now, Since

	"vektordeposu/dugum"  // AcDiskDepo, MetinBaslikBoyu
	"vektordeposu/vektor" // Boyut, Kodla
)

func main() {
	n := flag.Int("n", 1_000_000, "kayıt sayısı (id'ler 1'den n'e kadar)")
	veri := flag.String("veri", "", "düğümün veri klasörü (metin.dat ve vektor.dat burada oluşturulur)")
	tohum := flag.Uint64("tohum", 1, "rastgele vektörlerin tohumu (aynı tohum, aynı dosya)")
	flag.Parse()
	if *veri == "" || *n < 1 {
		flag.Usage()
		os.Exit(2)
	}
	log.SetFlags(0)
	if err := os.MkdirAll(*veri, 0o755); err != nil {
		log.Fatal(err)
	}

	basla := time.Now()
	// Sıra Kaydet'teki gibidir: önce metinler, sonra vektörler.
	err := dosyaYaz(filepath.Join(*veri, "metin.dat"), func(w *bufio.Writer) error {
		for id := 1; id <= *n; id++ {
			metin := fmt.Sprintf("Kayıt %d: şövalye kuleye çıktı.", id)
			// [id: 8][uzunluk: 4][crc32: 4][metin]
			b := make([]byte, 0, dugum.MetinBaslikBoyu+len(metin))
			b = binary.LittleEndian.AppendUint64(b, uint64(id))
			b = binary.LittleEndian.AppendUint32(b, uint32(len(metin)))
			b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE([]byte(metin)))
			if _, err := w.Write(append(b, metin...)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	r := rand.New(rand.NewPCG(*tohum, 0))
	err = dosyaYaz(filepath.Join(*veri, "vektor.dat"), func(w *bufio.Writer) error {
		for id := 1; id <= *n; id++ {
			// [id: 8][384 × float32]
			if _, err := w.Write(binary.LittleEndian.AppendUint64(nil, uint64(id))); err != nil {
				return err
			}
			if _, err := w.Write(vektor.Kodla(birimVektor(r))); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d kayıt %.1f sn'de yazıldı: %s\n", *n, time.Since(basla).Seconds(), *veri)

	basla = time.Now()
	d, err := dugum.AcDiskDepo(*veri)
	if err != nil {
		log.Fatal(err)
	}
	defer d.Kapat()
	if d.Sayi() != *n {
		log.Fatalf("doğrulama başarısız: %d kayıt okundu, beklenen %d", d.Sayi(), *n)
	}
	fmt.Printf("doğrulandı: AcDiskDepo %d kaydı %.1f sn'de açtı\n", d.Sayi(), time.Since(basla).Seconds())
}

// dosyaYaz, yeni bir dosya oluşturup doldurmakta ve en sonda fsync etmektedir.
// O_EXCL: dosya zaten varsa hata verir; gerçek bir düğümün verisi ezilmesin.
func dosyaYaz(ad string, doldur func(*bufio.Writer) error) error {
	f, err := os.OpenFile(ad, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 1<<20) // her kayıt için ayrı write yerine 1 MB'lık write'lar
	if err := doldur(w); err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Sync()
}

// birimVektor, rastgele yönde, uzunluğu 1 olan bir vektör üretmektedir. Embedder'ın
// vektörleri de birim uzunluktadır; iç çarpım bu sayede kosinüs benzerliğidir.
func birimVektor(r *rand.Rand) []float32 {
	v := make([]float32, vektor.Boyut)
	var kare float64
	for i := range v {
		v[i] = float32(r.NormFloat64())
		kare += float64(v[i]) * float64(v[i])
	}
	bolen := float32(math.Sqrt(kare))
	for i := range v {
		v[i] /= bolen
	}
	return v
}
