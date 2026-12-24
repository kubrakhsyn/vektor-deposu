package koordinator

// Görev 4 testleri: katalog.log, eşzamanlı ADD ve koordinatörün kurtarılması
// (yerlesim.go, 6. bölüm). Düğüm gerektiren testler, yerlesim_test.go'daki küçük
// kümeyi (kumeAc) kullanıyor.
//
// "Koordinatörü yeniden başlatmak" burada aynı klasörden yeni bir ShardYerlesim
// açmak demek. Gerçek kill -9 ile T4 denemesi scripts/cokme-testi.sh dosyasında.
//
// Çalıştırmak için:  go test -v ./koordinator/

import (
	"bytes"         // Equal, Clone
	"errors"        // Is, New
	"fmt"           // Sprintf
	"os"            // ReadFile, WriteFile, File
	"path/filepath" // Join
	"reflect"       // DeepEqual
	"sync"          // WaitGroup
	"testing"       // T
	"time"          // Millisecond, After
)

// ─── yardımcılar ───

// katalogAc, düğüm olmadan yalnızca katalogu açıyor.
func katalogAc(t *testing.T, klasor string) *ShardYerlesim {
	t.Helper()
	y, err := YeniShardYerlesim(nil, 2, klasor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { y.dosya.Close() })
	return y
}

func katalogDosyasi(klasor string) string { return filepath.Join(klasor, "katalog.log") }

func dosyaOku(t *testing.T, yol string) []byte {
	t.Helper()
	b, err := os.ReadFile(yol)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ucKayit, içinde 1, 2 ve 3 numaralı kayıtlar olan bir katalog.log'un baytları.
func ucKayit() []byte {
	b := katalogKodla(1, []uint32{1, 2})
	b = append(b, katalogKodla(2, []uint32{4, 5})...)
	return append(b, katalogKodla(3, []uint32{3, 1})...)
}

// ─── eşzamanlı ADD ───

// TestEszamanliAyniId: aynı id'yi 16 istemci aynı anda ekliyor, her birinin metni
// farklı. Yalnızca biri OK almalı, GET de onun metnini döndürmeli.
func TestEszamanliAyniId(t *testing.T) {
	k := kumeAc(t, 5, 2)
	for _, d := range k.depo {
		d.gecikme.Store(int64(20 * time.Millisecond)) // ADD'ler kesin üst üste binsin
	}
	for id := uint64(1); id <= 10; id++ {
		hatalar := make([]error, 16)
		basla := make(chan struct{})
		var wg sync.WaitGroup
		for i := range hatalar {
			wg.Go(func() {
				<-basla
				hatalar[i] = k.y.Ekle(arkaplan, id, fmt.Sprintf("istemci %d", i), denemeVektoru(id))
			})
		}
		close(basla)
		wg.Wait()

		kazanan := -1
		for i, err := range hatalar {
			switch {
			case err == nil && kazanan == -1:
				kazanan = i
			case err == nil:
				t.Fatalf("id %d: istemci %d ve %d ikisi de OK aldı", id, kazanan, i)
			case !errors.Is(err, ErrVar):
				t.Fatalf("id %d: ErrVar bekleniyordu: %v", id, err)
			}
		}
		if kazanan == -1 {
			t.Fatalf("id %d: hiçbiri OK almadı", id)
		}
		if m, err := k.y.Getir(arkaplan, id); m != fmt.Sprintf("istemci %d", kazanan) {
			t.Errorf("id %d: istemci %d OK aldı ama GET = %q, %v", id, kazanan, m, err)
		}
	}
	if len(k.y.suren) != 0 {
		t.Errorf("ADD'ler bitti ama ayrılmış id kaldı: %v", k.y.suren)
	}
}

// ─── yazma ───

// TestKatalogBicimi: dosyadaki baytlar anlattığımız biçimle aynı mı?
func TestKatalogBicimi(t *testing.T) {
	klasor := t.TempDir()
	if err := katalogAc(t, klasor).katalogEkle(7, []uint32{3, 5}); err != nil {
		t.Fatal(err)
	}
	b := dosyaOku(t, katalogDosyasi(klasor))
	if len(b) != 24 {
		t.Fatalf("kayıt %d bayt, 24 olmalı", len(b))
	}
	bas := []byte{7, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0} // id=7, adet=2
	son := []byte{3, 0, 0, 0, 5, 0, 0, 0}             // dugum-3, dugum-5
	if !bytes.Equal(b[:12], bas) || !bytes.Equal(b[16:], son) {
		t.Errorf("baytlar beklenenden farklı: % x", b)
	}
}

// TestFsyncOKdenOnce: fsync sürerken kayıt dosyada olmalı ama daha görünmemeli.
// Bu sırada GET de beklememeli (y.mu tutulmuyor olmalı).
func TestFsyncOKdenOnce(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 1)

	fsyncte, devam := make(chan struct{}), make(chan struct{})
	k.y.esitle = func(f *os.File) error {
		close(fsyncte)
		<-devam
		return f.Sync()
	}
	bitti := make(chan error, 1)
	go func() { bitti <- k.ekle(2) }()
	<-fsyncte

	if n := len(dosyaOku(t, katalogDosyasi(k.y.veri))); n != 48 {
		t.Errorf("fsync sırasında dosyada 48 bayt olmalı, %d var", n)
	}
	okundu := make(chan struct{})
	go func() {
		defer close(okundu)
		if _, err := k.y.Getir(arkaplan, 2); !errors.Is(err, ErrBulunamadi) {
			t.Errorf("fsync bitmeden kayıt göründü: %v", err)
		}
		if _, err := k.y.Getir(arkaplan, 1); err != nil {
			t.Errorf("GET 1: %v", err)
		}
	}()
	select {
	case <-okundu:
	case <-time.After(3 * time.Second):
		t.Error("fsync sürerken GET bekledi")
	}
	select {
	case err := <-bitti:
		t.Errorf("fsync bitmeden ADD döndü: %v", err)
	default:
	}
	close(devam)
	if err := <-bitti; err != nil {
		t.Fatal(err)
	}
	k.hepsiniOku(1, 2)
}

// TestFsyncHatasi: fsync hata verirse OK dönmemeli, kayıt görünmemeli ve katalog
// yeniden açılana kadar yeni kayıt almamalı. Eski kayıtlar okunmaya devam etmeli.
func TestFsyncHatasi(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 5)
	k.y.esitle = func(*os.File) error { return errors.New("deneme: disk hatası") }
	if err := k.ekle(6); err == nil {
		t.Fatal("fsync hatasına rağmen OK döndü")
	}
	if _, err := k.y.Getir(arkaplan, 6); !errors.Is(err, ErrBulunamadi) {
		t.Errorf("OK almamış kayıt göründü: %v", err)
	}
	k.y.esitle = (*os.File).Sync
	if err := k.ekle(7); err == nil {
		t.Error("fsync hatasından sonra yeni kayıt alındı")
	}
	k.hepsiniOku(1, 5)
}

// ─── açılış ve kurtarma ───

// TestKatalogGeriGelir: T4'ün küçük hali. Koordinatör yeniden açılınca eski
// kayıtlar okunmalı, tekrar eklenememeli, yeni kayıtlar eklenebilmeli.
func TestKatalogGeriGelir(t *testing.T) {
	k := kumeAc(t, 5, 2)
	k.hepsiniEkle(1, 1000)
	eski := k.y.katalog

	k.y = nil
	y, err := YeniShardYerlesim(k.kume, 2, filepath.Dir(k.kume.dosya))
	if err != nil {
		t.Fatal(err)
	}
	k.y = y
	if !reflect.DeepEqual(eski, y.katalog) {
		t.Fatalf("katalog değişti: önce %d, sonra %d kayıt", len(eski), y.Toplam())
	}
	k.hepsiniOku(1, 1000)
	if err := k.ekle(500); !errors.Is(err, ErrVar) {
		t.Errorf("eski id için ErrVar bekleniyordu: %v", err)
	}
	k.hepsiniEkle(1001, 1100)
	k.hepsiniOku(1, 1100)
}

// TestYarimSonKayit: son kayıt her olası baytta yarıda kalıyor. İlk iki kayıt
// durmalı, yarım kısım kesilmeli ve ardından eklenen kayıt da okunabilmeli.
func TestYarimSonKayit(t *testing.T) {
	tam := ucKayit()
	for boy := 48; boy < len(tam); boy++ {
		klasor := t.TempDir()
		if err := os.WriteFile(katalogDosyasi(klasor), tam[:boy], 0o644); err != nil {
			t.Fatal(err)
		}
		y := katalogAc(t, klasor)
		if y.Toplam() != 2 || len(dosyaOku(t, katalogDosyasi(klasor))) != 48 {
			t.Fatalf("%d bayt: %d kayıt yüklendi, 2 olmalı", boy, y.Toplam())
		}
		if err := y.katalogEkle(9, []uint32{1, 5}); err != nil {
			t.Fatal(err)
		}
		if z := katalogAc(t, klasor); z.Toplam() != 3 || !reflect.DeepEqual(z.katalog, y.katalog) {
			t.Fatalf("%d bayt: kesmeden sonra eklenen kayıt okunamadı: %v", boy, z.katalog)
		}
	}
}

// TestBozukSonKayit: son kaydın herhangi bir baytı değişmişse CRC bunu yakalamalı.
// Sonu sıfırlarla dolu dosya da (elektrik kesintisinde olabilir) kesilmeli.
func TestBozukSonKayit(t *testing.T) {
	tam := ucKayit()
	denemeler := [][]byte{append(bytes.Clone(tam[:48]), make([]byte, 100)...)}
	for i := 48; i < len(tam); i++ {
		b := bytes.Clone(tam)
		b[i] ^= 0x10
		denemeler = append(denemeler, b)
	}
	for i, b := range denemeler {
		klasor := t.TempDir()
		if err := os.WriteFile(katalogDosyasi(klasor), b, 0o644); err != nil {
			t.Fatal(err)
		}
		if y := katalogAc(t, klasor); y.Toplam() != 2 || y.son != 48 {
			t.Fatalf("deneme %d: %d kayıt, son %d", i, y.Toplam(), y.son)
		}
	}
}

// TestOrtadaBozulmaSilinmez: ortadaki bir kayıt bozuksa koordinatör açılmamalı ve
// dosyaya dokunmamalı. Yoksa arkadaki OK almış kayıtlar silinirdi.
func TestOrtadaBozulmaSilinmez(t *testing.T) {
	for i := range 48 {
		klasor := t.TempDir()
		b := ucKayit()
		b[i] ^= 0x10
		if err := os.WriteFile(katalogDosyasi(klasor), b, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := YeniShardYerlesim(nil, 2, klasor); err == nil {
			t.Fatalf("%d. bayt bozukken katalog açıldı", i)
		}
		if !bytes.Equal(b, dosyaOku(t, katalogDosyasi(klasor))) {
			t.Fatalf("%d. bayt: dosya değiştirildi", i)
		}
	}
}
