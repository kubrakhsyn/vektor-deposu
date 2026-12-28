package dugum

// ÜYE 2: bonus ölçüm M5(b), mmap ile aramada madvise ipuçları.
//
// Ödev metni, Tablo 7: "M1'deki mmap aramasında madvise(MADV_SEQUENTIAL) ve
// MADV_WILLNEED ipucu verilerek ve verilmeden, soğuk ve sıcak önbellekte."
//
// M1 ile aynı 1.000.000 kayıtlık klasörü kullanır:
//
//	M1_KLASOR=/m1/dugum-1 go test -run xxx -bench M5b -benchtime 5x -count 3 ./dugum/
//
// ─── madvise NE YAPAR? ─────────────────────────────────────────────────────
//
// Çekirdeğe, eşlenmiş bir bölgeyi nasıl kullanacağımızı önceden söyler. Verinin
// kendisini ve aramanın sonucunu değiştirmez, yalnızca hızı etkileyebilir:
//
//	ipucusuz         çekirdek, sayfalara sırayla dokunduğumuzu kendisi fark eder ve
//	                 ileriyi okur (readahead)
//	MADV_SEQUENTIAL  "baştan sona sırayla okuyacağım": ileri okuma penceresi büyür
//	MADV_WILLNEED    "hepsine yakında ihtiyacım var": çekirdek okumayı hemen başlatır
//
// Bu dosya yalnızca ölçüm içindir, arama.go'da madvise kullanılmaz.

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// BenchmarkM5b, DiskDepo.Ara'yı (teslim edilen kod) üç ipucuyla ölçer.
//
// İpucu eşlemeye yapışır: aynı eşleme kullanılsaydı bir ölçümün ipucu sonrakini de
// etkilerdi. Bu yüzden her aramadan önce, sıcakta da soğukta da, eşleme yeniden
// açılır. M1'in sıcak ölçümünde eşleme açık kalıyordu; buradaki minor fault
// sayısının M1'dekinden yüksek olmasının nedeni budur.
//
// madvise çağrısı süreye dahildir, çünkü WILLNEED işin bir kısmını o sırada yapar.
func BenchmarkM5b(b *testing.B) {
	klasor := os.Getenv("M1_KLASOR")
	if klasor == "" {
		b.Skip("M1_KLASOR verilmedi (dosyanın başındaki açıklamaya bakınız)")
	}
	dosya := filepath.Join(klasor, "vektor.dat")
	d := ac(b, klasor)
	sorgu := rastgeleVektor(42)

	const ipucuYok = -1
	for _, o := range []struct {
		ad    string
		ipucu int
		soguk bool
	}{
		{"sicak/ipucusuz", ipucuYok, false},
		{"sicak/sequential", unix.MADV_SEQUENTIAL, false},
		{"sicak/willneed", unix.MADV_WILLNEED, false},
		{"soguk/ipucusuz", ipucuYok, true},
		{"soguk/sequential", unix.MADV_SEQUENTIAL, true},
		{"soguk/willneed", unix.MADV_WILLNEED, true},
	} {
		b.Run(o.ad, func(b *testing.B) {
			if _, err := d.Ara(sorgu, 10); err != nil { // ısınma: dosya önbelleğe girsin
				b.Fatal(err)
			}
			var minor, major, blok int64
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				if o.soguk {
					onbellektenAt(b, d, dosya) // eşlemeyi de yeniler
				} else {
					eslemeyiYenile(b, d)
				}
				// İpucu, eşlemenin yalnızca kayıt olan kısmı içindir; sondaki boş pay
				// dosyanın dışındadır.
				bolge := d.esleme.b[:d.kayit*VektorKayitBoyu]
				var once, sonra unix.Rusage
				unix.Getrusage(unix.RUSAGE_SELF, &once)

				b.StartTimer()
				var err error
				if o.ipucu != ipucuYok {
					err = unix.Madvise(bolge, o.ipucu)
				}
				if err == nil {
					_, err = d.Ara(sorgu, 10)
				}
				b.StopTimer()

				unix.Getrusage(unix.RUSAGE_SELF, &sonra)
				if err != nil {
					b.Fatal(err)
				}
				minor += sonra.Minflt - once.Minflt
				major += sonra.Majflt - once.Majflt
				blok += sonra.Inblock - once.Inblock
				b.StartTimer()
			}
			n := float64(b.N)
			b.ReportMetric(b.Elapsed().Seconds()/n*1000, "ms/arama")
			b.ReportMetric(float64(minor)/n, "minor/arama")
			b.ReportMetric(float64(major)/n, "major/arama")
			// Inblock 512 baytlık bloklardır. Sıcakta 0, soğukta dosya boyu (~1544 MB)
			// çıkmalıdır; dosyanın önbellekten gerçekten atıldığını gösterir.
			b.ReportMetric(float64(blok)*512/1e6/n, "diskMB/arama")
			b.ReportMetric(0, "ns/op") // ms/arama yeterli
		})
	}
}

// eslemeyiYenile, eşlemeyi kapatıp yeniden açar. Dosya önbellekte kalır.
func eslemeyiYenile(b *testing.B, d *DiskDepo) {
	b.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.eslemeyiKapat()
	if err := d.esle(); err != nil {
		b.Fatal(err)
	}
}
