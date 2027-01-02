package dugum

// ÜYE 1 (KUBRA): disk.go'nun testleri ve M2 ölçümü.
//
//	go test -v -race ./dugum/                                  bütün testler
//	go test -run xxx -bench M2 -benchtime 2000x -count 3 ./dugum/   M2 ölçümü
//
// Buradaki TestKill9, ödevdeki T3 senaryosunun düğüm tarafıdır: gerçek bir
// süreç gerçekten SIGKILL ile öldürülmektedir. Bütün kümeyle T3 için
// scripts/cokme-testi.sh yazılacaktır (Üye 4).

import (
	"bufio"   // NewScanner
	"bytes"   // Repeat
	"errors"  // New, Is
	"fmt"     // Sprintf, Println
	"os"      // Args, Getenv, ReadFile, WriteFile
	"os/exec" // Command
	"path/filepath"
	"strconv" // ParseUint
	"strings" // Repeat
	"sync"    // WaitGroup
	"sync/atomic"
	"testing"
	"time" // Sleep

	"vektordeposu/vektor"
)

// ─── yardımcılar ───

func ac(t testing.TB, klasor string) *DiskDepo {
	t.Helper()
	d, err := AcDiskDepo(klasor)
	if err != nil {
		t.Fatalf("AcDiskDepo: %v", err)
	}
	t.Cleanup(func() { d.Kapat() })
	return d
}

func ornekMetin(id uint64) string {
	return fmt.Sprintf("Kayıt %d: şövalye %s kuleye çıktı.", id, strings.Repeat("çok ", int(id%7)))
}

func ornekVektor(id uint64) []byte { return bytes.Repeat([]byte{byte(id), 1, 2, 60}, vektor.Boyut) }

func yaz(t testing.TB, d *DiskDepo, idler ...uint64) {
	t.Helper()
	for _, id := range idler {
		if err := d.Kaydet(id, ornekMetin(id), ornekVektor(id)); err != nil {
			t.Fatalf("Kaydet(%d): %v", id, err)
		}
	}
}

// dogrula: depoda tam olarak bu id'ler, doğru metinlerle bulunmalı; vektor.dat da
// aynı sırada aynı vektörleri içermelidir.
func dogrula(t *testing.T, d *DiskDepo, klasor string, idler ...uint64) {
	t.Helper()
	if d.Sayi() != len(idler) {
		t.Fatalf("Sayi() = %d, beklenen %d", d.Sayi(), len(idler))
	}
	var beklenen []byte
	for _, id := range idler {
		m, ok, err := d.Getir(id)
		if err != nil || !ok || m != ornekMetin(id) {
			t.Fatalf("Getir(%d) = %q, %v, %v", id, m, ok, err)
		}
		beklenen = append(beklenen, vektorKaydiKodla(id, ornekVektor(id))...)
	}
	if b := oku(t, klasor, "vektor.dat"); !bytes.Equal(b, beklenen) {
		t.Fatalf("vektor.dat beklenenden farklı (%d bayt, beklenen %d)", len(b), len(beklenen))
	}
}

func oku(t testing.TB, klasor, ad string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(klasor, ad))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func dosyaYaz(t testing.TB, klasor, ad string, b []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(klasor, ad), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// ─── yazma (A1) ───

// Diskteki baytlar ödev metni 5.1'deki biçimle birebir aynı mı? Beklenen değerler
// elle yazılmıştır; kodun kendi fonksiyonlarıyla üretilseydi hata gizlenebilirdi.
func TestDosyaBicimi(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	if err := d.Kaydet(0x0102, "123456789", ornekVektor(5)); err != nil {
		t.Fatal(err)
	}
	// "123456789" metninin IEEE CRC32'si bilinen denetim değeridir: 0xCBF43926
	beklenen := append([]byte{2, 1, 0, 0, 0, 0, 0, 0, 9, 0, 0, 0, 0x26, 0x39, 0xF4, 0xCB}, "123456789"...)
	if b := oku(t, k, "metin.dat"); !bytes.Equal(b, beklenen) {
		t.Errorf("metin.dat = % x\nbeklenen    % x", b, beklenen)
	}
	v := oku(t, k, "vektor.dat")
	if len(v) != 1544 || !bytes.Equal(v[:8], beklenen[:8]) || !bytes.Equal(v[8:], ornekVektor(5)) {
		t.Errorf("vektor.dat biçimi yanlış (%d bayt)", len(v))
	}
}

func TestKaydetKapatAc(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 7, 0, 1<<64-1)
	dogrula(t, d, k, 7, 0, 1<<64-1)
	if _, ok, err := d.Getir(99); ok || err != nil {
		t.Errorf("olmayan id: ok=%v err=%v", ok, err)
	}
	d.Kapat()
	if err := d.Kaydet(8, "x", ornekVektor(8)); !errors.Is(err, errKapali) {
		t.Errorf("kapalı depoya Kaydet: %v", err)
	}
	d = ac(t, k)
	yaz(t, d, 8)
	dogrula(t, d, k, 7, 0, 1<<64-1, 8)
}

func TestIdempotent(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 1, 2)
	once := len(oku(t, k, "metin.dat"))
	if err := d.Kaydet(1, "başka metin", ornekVektor(9)); err != nil {
		t.Fatal(err)
	}
	if len(oku(t, k, "metin.dat")) != once {
		t.Error("aynı id diske ikinci kez yazıldı")
	}
	dogrula(t, d, k, 1, 2) // ilk metin kalmalı
}

func TestGecersizGirdi(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	for ad, err := range map[string]error{
		"boş metin":   d.Kaydet(1, "", ornekVektor(1)),
		"uzun metin":  d.Kaydet(1, strings.Repeat("a", 4097), ornekVektor(1)),
		"kısa vektör": d.Kaydet(1, "a", make([]byte, 10)),
	} {
		if err == nil {
			t.Errorf("%s kabul edildi", ad)
		}
	}
	if err := d.Kaydet(2, strings.Repeat("a", 4096), ornekVektor(2)); err != nil {
		t.Errorf("4096 bayt kabul edilmeliydi: %v", err)
	}
}

// 8 goroutine aynı 50 id'yi aynı anda kaydediyor: her id bir kez yazılmalı.
// -race ile çalıştırıldığında kilit hataları da yakalanır.
func TestEszamanli(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for id := range uint64(50) {
				if err := d.Kaydet(id, ornekMetin(id), ornekVektor(id)); err != nil {
					t.Errorf("Kaydet(%d): %v", id, err)
				}
				if m, ok, err := d.Getir(id); !ok || err != nil || m != ornekMetin(id) {
					t.Errorf("Getir(%d) = %q, %v, %v", id, m, ok, err)
				}
			}
		})
	}
	wg.Wait()
	d.Kapat()
	if d = ac(t, k); d.Sayi() != 50 {
		t.Errorf("Sayi() = %d, beklenen 50", d.Sayi())
	}
}

// ─── kurtarma (A2) ───

// Çökmeyi taklit eder: 3. kaydın yazılması HER olası baytta kesilir. Her
// seferinde ilk iki kayıt sağlam kalmalı, yenisi eklenebilmelidir.
func TestYarimKayitHerBaytta(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 1, 2)
	m2, v2 := len(oku(t, k, "metin.dat")), len(oku(t, k, "vektor.dat"))
	yaz(t, d, 3)
	d.Kapat()
	m, v := oku(t, k, "metin.dat"), oku(t, k, "vektor.dat")

	dene := func(mBoy, vBoy int, idler ...uint64) {
		t.Helper()
		dosyaYaz(t, k, "metin.dat", m[:mBoy])
		dosyaYaz(t, k, "vektor.dat", v[:vBoy])
		d := ac(t, k)
		defer d.Kapat()
		dogrula(t, d, k, idler...)
		yaz(t, d, 4)
		dogrula(t, d, k, append(idler, 4)...)
	}
	for b := m2; b <= len(m); b++ { // metin yazılırken öldü
		dene(b, v2, 1, 2)
	}
	for b := v2; b < len(v); b += 97 { // vektör yazılırken öldü
		dene(len(m), b, 1, 2)
	}
	dene(len(m), len(v)-1, 1, 2)
	dene(len(m), len(v), 1, 2, 3) // ikisi de yazıldı, onay gönderilemedi
}

func TestBozukSonKayit(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 1, 2, 3)
	d.Kapat()
	m := oku(t, k, "metin.dat")
	m[len(m)-1] ^= 1 // tek bit
	dosyaYaz(t, k, "metin.dat", m)
	dogrula(t, ac(t, k), k, 1, 2)
}

// Elektrik kesintisinde dosyanın sonu sıfır baytlarla dolu kalabilir.
func TestSifirlarlaDoluSon(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 1)
	d.Kapat()
	dosyaYaz(t, k, "metin.dat", append(oku(t, k, "metin.dat"), make([]byte, 40)...))
	dogrula(t, ac(t, k), k, 1)
}

// Elektrik, vektörün fsync'i bitmeden kesilirse vektor.dat uzamış ama son kayıt
// sıfır kalmış olabilir. O kayda OK verilmemiştir: yalnızca o silinmeli, düğüm
// açılmalı ve aynı id yeniden eklenebilmelidir. Sıfır kalan kayıt ortadaysa sebep
// bu olamaz; depo açılmamalı ve dosyalara dokunmamalıdır.
func TestSonVektorSifirKalirsa(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 1, 2, 3)
	d.Kapat()
	m, v := oku(t, k, "metin.dat"), oku(t, k, "vektor.dat")
	sifirla := func(sira int) []byte { // sira: 0'dan başlar
		b := bytes.Clone(v)
		clear(b[sira*VektorKayitBoyu : (sira+1)*VektorKayitBoyu])
		return b
	}

	dosyaYaz(t, k, "vektor.dat", sifirla(2))
	d = ac(t, k)
	dogrula(t, d, k, 1, 2)
	yaz(t, d, 3)
	dogrula(t, d, k, 1, 2, 3)
	d.Kapat()

	ortasi := sifirla(1)
	dosyaYaz(t, k, "metin.dat", m)
	dosyaYaz(t, k, "vektor.dat", ortasi)
	if d, err := AcDiskDepo(k); err == nil {
		d.Kapat()
		t.Fatal("ortası bozuk depo açıldı")
	}
	if !bytes.Equal(oku(t, k, "metin.dat"), m) || !bytes.Equal(oku(t, k, "vektor.dat"), ortasi) {
		t.Error("bozuk dosyalar değiştirildi")
	}
}

// Bozulma dosyanın ORTASINDAYSA kesmek, OK verilmiş kayıtları silerdi. Depo
// açılmamalı ve dosyalara dokunmamalıdır.
func TestOrtadaBozulmaSilinmez(t *testing.T) {
	boz := map[string]func(m, v []byte) ([]byte, []byte){
		"metin":     func(m, v []byte) ([]byte, []byte) { m[20] ^= 1; return m, v },
		"id":        func(m, v []byte) ([]byte, []byte) { m[0] ^= 1; return m, v },
		"vektorler": func(m, v []byte) ([]byte, []byte) { return m, v[:1544] },
	}
	for ad, f := range boz {
		t.Run(ad, func(t *testing.T) {
			k := t.TempDir()
			d := ac(t, k)
			yaz(t, d, 1, 2, 3, 4, 5)
			d.Kapat()
			m, v := f(oku(t, k, "metin.dat"), oku(t, k, "vektor.dat"))
			dosyaYaz(t, k, "metin.dat", m)
			dosyaYaz(t, k, "vektor.dat", v)
			if d, err := AcDiskDepo(k); err == nil {
				d.Kapat()
				t.Fatal("bozuk depo açıldı")
			}
			if !bytes.Equal(oku(t, k, "metin.dat"), m) || !bytes.Equal(oku(t, k, "vektor.dat"), v) {
				t.Error("bozuk dosyalar değiştirildi")
			}
		})
	}
}

// fsync hata verirse OK dönülmemeli, depo yeni kayıt almamalı ama eski kayıtlar
// okunabilmelidir.
func TestFsyncHatasi(t *testing.T) {
	for _, kacinci := range []int{1, 2} { // 1: metin.dat, 2: vektor.dat
		k := t.TempDir()
		d := ac(t, k)
		yaz(t, d, 1)
		sayac := 0
		d.esitle = func(f *os.File) error {
			if sayac++; sayac == kacinci {
				return errors.New("yapay disk hatası")
			}
			return f.Sync()
		}
		if d.Kaydet(2, ornekMetin(2), ornekVektor(2)) == nil {
			t.Fatal("fsync hatasına rağmen onay verildi")
		}
		if d.Kaydet(3, ornekMetin(3), ornekVektor(3)) == nil {
			t.Fatal("fsync hatasından sonra kayıt kabul edildi")
		}
		dogrula(t, d, k, 1)
		d.Kapat()
		d = ac(t, k) // yeniden açılınca devam edebilmeli
		yaz(t, d, 2)
		dogrula(t, d, k, 1, 2)
	}
}

// Kurtarma, kabul ettiği kayıtları fsync etmeli. Düğüm write ile fsync arasında
// öldüyse son kayıt tam görünür ama yalnızca sayfa önbelleğinde olabilir. Elektrik
// kesintisini testte yapamayız; bunun yerine fsync'in çağrıldığını, kesmeden SONRA
// çağrıldığını ve hata verirse deponun açılmadığını denetliyoruz.
func TestKurtarmaFsyncEder(t *testing.T) {
	k := t.TempDir()
	d := ac(t, k)
	yaz(t, d, 1, 2)
	d.Kapat()
	m, v := oku(t, k, "metin.dat"), oku(t, k, "vektor.dat")

	// kurtar'ı, fsync'i izleyen bir esitle ile çalıştırır. Dönen harita: dosya adı →
	// son fsync anındaki dosya boyu.
	kurtar := func(hatali string) (map[string]int64, error) {
		boylar := map[string]int64{}
		d := &DiskDepo{klasor: k, ofset: map[uint64]int64{}, esitle: func(f *os.File) error {
			ad := filepath.Base(f.Name())
			if ad == hatali {
				return errors.New("yapay disk hatası")
			}
			b, err := boyut(f)
			boylar[ad] = b
			return errors.Join(err, f.Sync())
		}}
		defer d.Kapat()
		if err := d.dosyalariAc(); err != nil {
			t.Fatal(err)
		}
		return boylar, d.kurtar()
	}

	for ad, ek := range map[string]int{"kesilecek bir şey yok": 0, "vektör yarım": 100} {
		t.Run(ad, func(t *testing.T) {
			dosyaYaz(t, k, "metin.dat", m)
			dosyaYaz(t, k, "vektor.dat", append(bytes.Clone(v), make([]byte, ek)...))
			boylar, err := kurtar("")
			if err != nil {
				t.Fatal(err)
			}
			if boylar["metin.dat"] != int64(len(m)) || boylar["vektor.dat"] != int64(len(v)) {
				t.Errorf("fsync anındaki boylar %v; beklenen metin.dat %d, vektor.dat %d", boylar, len(m), len(v))
			}
		})
	}
	for _, ad := range []string{"metin.dat", "vektor.dat"} {
		if _, err := kurtar(ad); err == nil {
			t.Errorf("%s fsync edilemediği hâlde kurtarma başarılı sayıldı", ad)
		}
	}
}

// ─── gerçek kill -9 (T3, düğüm tarafı) ───

const cocukOrtami = "DISKDEPO_COCUK"

// TestMain: test programı kendini çocuk süreç olarak yeniden başlatır. Çocuk,
// ölene kadar kayıt yazar ve her onaydan SONRA id'yi stdout'a basar.
func TestMain(m *testing.M) {
	if k := os.Getenv(cocukOrtami); k != "" {
		cocuk(k)
		return
	}
	os.Exit(m.Run())
}

func cocuk(klasor string) {
	d, err := AcDiskDepo(klasor)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var sonraki atomic.Uint64
	sonraki.Store(uint64(d.Sayi()))
	for range 4 { // eşzamanlı 4 yazar
		go func() {
			for {
				id := sonraki.Add(1)
				if err := d.Kaydet(id, ornekMetin(id), ornekVektor(id)); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				fmt.Println(id) // "OK bir sözdür": bundan sonra kaybolmamalı
			}
		}()
	}
	select {}
}

func TestKill9(t *testing.T) {
	k := t.TempDir()
	onayli := map[uint64]bool{}
	for tur := range 10 {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), cocukOrtami+"="+k)
		c.Stderr = os.Stderr
		boru, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		yeni := 0
		s := bufio.NewScanner(boru)
		for s.Scan() {
			id, err := strconv.ParseUint(s.Text(), 10, 64)
			if err != nil {
				break // ölürken yarım kalan satır
			}
			onayli[id] = true
			if yeni++; yeni == 1 {
				// İlk onaydan sonra, her turda farklı bir anda öldür.
				time.AfterFunc(time.Duration(20+tur*13)*time.Millisecond, func() { c.Process.Kill() })
			}
		}
		c.Wait()
		if yeni == 0 {
			t.Fatal("çocuk hiç kayıt yazamadı")
		}

		d := ac(t, k) // kurtarma burada çalışır
		for id := range onayli {
			if m, ok, err := d.Getir(id); !ok || err != nil || m != ornekMetin(id) {
				t.Fatalf("tur %d: OK almış id %d kayboldu (%q, %v, %v)", tur, id, m, ok, err)
			}
		}
		if d.Sayi() < len(onayli) {
			t.Fatalf("tur %d: Sayi() = %d < %d onaylı", tur, d.Sayi(), len(onayli))
		}
		d.Kapat()
	}
	t.Logf("10 kill -9 sonrası OK almış %d kaydın hepsi okundu", len(onayli))
}

// ─── M2 ölçümü ───

// BenchmarkM2, saniyedeki Kaydet sayısını fsync ile ve fsync olmadan ölçer.
// fsync'siz sürüm YALNIZCA ölçüm içindir: d.esitle burada boş bir fonksiyonla
// değiştirilir, teslim edilen kodda fsync her zaman yapılır.
func BenchmarkM2(b *testing.B) {
	for _, o := range []struct {
		ad     string
		esitle func(*os.File) error
	}{
		{"fsync", (*os.File).Sync},
		{"fsyncsiz", func(*os.File) error { return nil }},
	} {
		b.Run(o.ad, func(b *testing.B) {
			d := ac(b, b.TempDir())
			d.esitle = o.esitle
			v := ornekVektor(1)
			b.ResetTimer()
			for i := range b.N {
				if err := d.Kaydet(uint64(i), "Draven taş kuleden kırk düğümlü beyaz kuşağı çalıp kaçtı.", v); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "kayit/sn")
		})
	}
}
