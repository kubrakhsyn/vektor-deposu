package dugum

// ÜYE 2: arama.go'nun testleri ve M1 ölçümü.
//
//	go test -v -race -run Ara ./dugum/        arama testleri
//
// M1 için önce 1.000.000 kayıtlık bir klasör üretilir, sonra ölçüm çalıştırılır:
//
//	go run ./cmd/toplu-yukle -n 1000000 -veri /m1/dugum-1
//	M1_KLASOR=/m1/dugum-1 go test -run xxx -bench M1 -benchtime 5x -count 3 ./dugum/

import (
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"

	"vektordeposu/vektor"
)

// ─── yardımcılar ───

// rastgeleVektor, tohumu verilen birim uzunlukta bir vektördür (aynı tohum, aynı vektör).
func rastgeleVektor(tohum uint64) []float32 {
	r := rand.New(rand.NewPCG(tohum, 0))
	v := make([]float32, vektor.Boyut)
	var kare float64
	for i := range v {
		v[i] = float32(r.NormFloat64())
		kare += float64(v[i]) * float64(v[i])
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(kare))
	}
	return v
}

// hizliAc, fsync'i kapatılmış bir depo açar. Bu testler kalıcılığı değil aramayı
// denediği için binlerce fsync beklemek gereksizdir.
func hizliAc(t testing.TB, klasor string) *DiskDepo {
	d := ac(t, klasor)
	d.esitle = func(*os.File) error { return nil }
	return d
}

func ekleRastgele(t testing.TB, d Depo, id uint64) {
	t.Helper()
	if err := d.Kaydet(id, ornekMetin(id), vektor.Kodla(rastgeleVektor(id))); err != nil {
		t.Fatalf("Kaydet(%d): %v", id, err)
	}
}

func araTamam(t testing.TB, d Depo, sorgu []float32, k int) []vektor.Sonuc {
	t.Helper()
	s, err := d.Ara(sorgu, k)
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	return s
}

// ─── doğruluk ───

// ayniSonuc, iki aramada aynı kayıtların aynı sırada geldiğini denetler. Skorlarda
// 1e-6'ya kadar fark kabul edilir: BellekDepo, Mac'te sonucu biraz farklı yuvarlayan
// vektor.IcCarpim'i kullanır (bkz. icCarpim).
func ayniSonuc(a, b []vektor.Sonuc) bool {
	return slices.EqualFunc(a, b, func(x, y vektor.Sonuc) bool {
		return x.ID == y.ID && x.Metin == y.Metin && math.Abs(float64(x.Skor-y.Skor)) < 1e-6
	})
}

// Hocanın hazır BellekDepo'su doğru cevabı bilir. DiskDepo aynı kayıtlarla aynı
// id'leri, skorları ve metinleri döndürmelidir. Kayıt sayısı eşlemenin ilk
// boyunu iki kez aşar; yani büyütme de denenmiş olur.
func TestAraBellekDepoIleAyni(t *testing.T) {
	k := t.TempDir()
	disk, bellek := hizliAc(t, k), YeniBellekDepo()
	karsilastir := func(d *DiskDepo) {
		t.Helper()
		for s := range uint64(5) {
			for _, kac := range []int{1, 10, 100} {
				sorgu := rastgeleVektor(1_000_000 + s)
				if a, b := araTamam(t, d, sorgu, kac), araTamam(t, bellek, sorgu, kac); !ayniSonuc(a, b) {
					t.Fatalf("%d kayıt, k=%d: sonuçlar farklı\ndisk   %v\nbellek %v", d.Sayi(), kac, a, b)
				}
			}
		}
	}
	for id := range uint64(5 * EnAzEsleme) {
		ekleRastgele(t, disk, id)
		ekleRastgele(t, bellek, id)
		switch id + 1 { // eşlemenin dolduğu ve taştığı anlar
		case 1, EnAzEsleme, EnAzEsleme + 1, 2*EnAzEsleme + 3:
			karsilastir(disk)
		}
	}
	karsilastir(disk)
	disk.Kapat()
	karsilastir(ac(t, k)) // yeniden açılınca da aynı
}

func TestAraSinirDurumlari(t *testing.T) {
	d := ac(t, t.TempDir())
	sorgu := rastgeleVektor(1)
	if s := araTamam(t, d, sorgu, 10); len(s) != 0 { // boş dosyada mmap
		t.Errorf("boş depo %d sonuç döndürdü", len(s))
	}
	ekleRastgele(t, d, 1)
	ekleRastgele(t, d, 2)
	if s := araTamam(t, d, sorgu, 10); len(s) != 2 || s[0].ID != 1 || math.Abs(float64(s[0].Skor)-1) > 1e-5 {
		t.Errorf("k > kayıt sayısı: %v", s) // kendi vektörünü arayan, skoru 1 olan kaydı bulmalı
	}
	if s := araTamam(t, d, sorgu, 0); len(s) != 0 {
		t.Errorf("k=0: %v", s)
	}
	if _, err := d.Ara(sorgu[:10], 1); !errors.Is(err, vektor.ErrBoyut) {
		t.Errorf("kısa sorgu: %v", err)
	}
	d.Kapat()
	if _, err := d.Ara(sorgu, 1); !errors.Is(err, errKapali) {
		t.Errorf("kapalı depoda Ara: %v", err)
	}
}

// Bütün skorlar eşitse küçük id'ler kazanmalıdır. Kayıtlar büyükten küçüğe
// eklendiği için doğru cevap en sonda gelir; eşik onları elememelidir.
func TestAraEsitSkor(t *testing.T) {
	d := hizliAc(t, t.TempDir())
	const n = 2*adayTamponu + 10
	v := vektor.Kodla(rastgeleVektor(1))
	for id := uint64(n); id > 0; id-- {
		if err := d.Kaydet(id, "aynı", v); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range araTamam(t, d, rastgeleVektor(2), 5) {
		if s.ID != uint64(i+1) {
			t.Errorf("%d. sonuç id %d, beklenen %d", i+1, s.ID, i+1)
		}
	}
}

// ─── eşzamanlılık ───

// Bir yazar kayıt eklerken 4 goroutine arama yapar. Eşleme bu sırada birkaç kez
// büyür; munmap erken yapılsaydı test SIGSEGV ile çökerdi. Ayrıca onaylanmış her
// kayıt, onaydan sonra başlayan aramada bulunmalıdır.
func TestAraKaydetEszamanli(t *testing.T) {
	d := hizliAc(t, t.TempDir())
	ekleRastgele(t, d, 1)
	var son atomic.Uint64
	son.Store(1)
	bitti := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				id := son.Load()
				s, err := d.Ara(rastgeleVektor(id), 3)
				if err != nil || len(s) == 0 || s[0].ID != id || s[0].Metin != ornekMetin(id) {
					t.Errorf("onaylı id %d bulunamadı: %v, %v", id, s, err)
					return
				}
				select {
				case <-bitti:
					return
				default:
				}
			}
		})
	}
	for id := uint64(2); id <= 5*EnAzEsleme; id++ {
		ekleRastgele(t, d, id)
		son.Store(id)
	}
	close(bitti)
	wg.Wait()
}

// Aramalar sürerken Kapat çağrılırsa süreç çökmemeli ve kilitlenmemelidir.
func TestAraSirasindaKapat(t *testing.T) {
	d := hizliAc(t, t.TempDir())
	for id := range uint64(2000) {
		ekleRastgele(t, d, id)
	}
	var wg sync.WaitGroup
	basladi := make(chan struct{}, 4)
	for range 4 {
		wg.Go(func() {
			for i := 0; ; i++ {
				_, err := d.Ara(rastgeleVektor(1), 3)
				if errors.Is(err, errKapali) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				if i == 0 {
					basladi <- struct{}{}
				}
			}
		})
	}
	for range 4 {
		<-basladi
	}
	d.Kapat()
	wg.Wait()
}

// ─── M1 ölçümü ───

// BenchmarkM1, aynı aramayı iki yöntemle ölçer:
//
//	read   her aramada bütün vektor.dat bir tampona okunur, sonra taranır
//	mmap   DiskDepo.Ara (teslim edilen kod)
//
// sıcak: dosya sayfa önbelleğinde. soğuk: her aramadan önce dosya önbellekten
// atılır. Page fault sayıları getrusage ile, arama başına ortalama verilir.
func BenchmarkM1(b *testing.B) {
	klasor := os.Getenv("M1_KLASOR")
	if klasor == "" {
		b.Skip("M1_KLASOR verilmedi (dosyanın başındaki açıklamaya bakınız)")
	}
	dosya := filepath.Join(klasor, "vektor.dat")
	d := ac(b, klasor)
	sorgu := rastgeleVektor(42)

	readIle := func() error {
		f, err := os.Open(dosya)
		if err != nil {
			return err
		}
		defer f.Close()
		boy, err := boyut(f)
		if err != nil {
			return err
		}
		tampon := make([]byte, boy)
		if _, err := io.ReadFull(f, tampon); err != nil {
			return err
		}
		tara(tampon, sorgu, 10)
		return nil
	}
	mmapIle := func() error {
		_, err := d.Ara(sorgu, 10)
		return err
	}

	for _, o := range []struct {
		ad    string
		ara   func() error
		soguk bool
	}{
		{"sicak/read", readIle, false},
		{"sicak/mmap", mmapIle, false},
		{"soguk/read", readIle, true},
		{"soguk/mmap", mmapIle, true},
	} {
		b.Run(o.ad, func(b *testing.B) {
			if err := o.ara(); err != nil { // ısınma: dosya önbelleğe girsin
				b.Fatal(err)
			}
			var minor, major int64
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				debug.FreeOSMemory() // önceki turun 1,5 GB'lık read tamponu geri verilsin
				if o.soguk {
					onbellektenAt(b, d, dosya)
				}
				var once, sonra unix.Rusage
				unix.Getrusage(unix.RUSAGE_SELF, &once)
				b.StartTimer()
				err := o.ara()
				b.StopTimer()
				unix.Getrusage(unix.RUSAGE_SELF, &sonra)
				if err != nil {
					b.Fatal(err)
				}
				minor += sonra.Minflt - once.Minflt
				major += sonra.Majflt - once.Majflt
				b.StartTimer()
			}
			b.ReportMetric(b.Elapsed().Seconds()/float64(b.N)*1000, "ms/arama")
			b.ReportMetric(float64(minor)/float64(b.N), "minor/arama")
			b.ReportMetric(float64(major)/float64(b.N), "major/arama")
			b.ReportMetric(0, "ns/op") // ms/arama yeterli
		})
	}
}

// onbellektenAt, vektor.dat'ın sayfalarını önbellekten atar. Eşlenmiş sayfalar
// atılamadığı için önce eşleme kapatılır, sonra yeniden açılır.
func onbellektenAt(b *testing.B, d *DiskDepo, dosya string) {
	b.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.eslemeyiKapat()
	f, err := os.OpenFile(dosya, os.O_RDWR, 0)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	if err := f.Sync(); err != nil { // kirli sayfa atılamaz
		b.Fatal(err)
	}
	if err := unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
		b.Fatal(err)
	}
	if err := d.esle(); err != nil {
		b.Fatal(err)
	}
}

// Skor, Mac'te de Windows'ta da bit bit aynı çıkmalıdır (neden: icCarpim'in
// açıklaması). Beklenen değerler amd64'te hesaplanmıştır. icCarpim'deki float32(...)
// çevrimi silinirse bu test amd64'te yine geçer ama arm64'te (Apple M) kalır.
func TestIcCarpimHerIslemcideAyni(t *testing.T) {
	// Vektörler tam sayılardan üretilir; rastgeleVektor'ün kendi hesabı da
	// işlemciye göre değişebilir ve neyin farklı olduğu anlaşılmazdı.
	vektorYap := func(r *rand.Rand) []float32 {
		v := make([]float32, vektor.Boyut)
		for i := range v {
			v[i] = float32(r.IntN(2_000_001)-1_000_000) / 20_000_000 // -0,05 ile 0,05 arası
		}
		return v
	}
	r := rand.New(rand.NewPCG(7, 0))
	for i, beklenen := range []uint32{0xbcb051b6, 0xbb31d26a, 0xbc6ae582, 0x3ca1ef17, 0xbcac6770, 0x3cc677bb, 0x3c451ab7, 0xbc674b6b} {
		skor := icCarpim(vektorYap(r), vektorYap(r))
		if b := math.Float32bits(skor); b != beklenen {
			t.Errorf("%d. çift: skor %v (%#x), beklenen %#x", i+1, skor, b, beklenen)
		}
	}
}
