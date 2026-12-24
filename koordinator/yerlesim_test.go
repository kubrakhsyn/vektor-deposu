package koordinator

// Görev 3 testleri (yerlesim.go).
//
// Bu testler Docker istemiyor. Her test aynı programın içinde birkaç gerçek gRPC
// düğümü açıyor (hazır BellekDepo ile) ve ShardYerlesim'i onlarla deniyor.
// Düğümün ölmesi, donması ya da yavaşlaması burada taklit ediliyor.
//
// Çalıştırmak için:  go test -v ./koordinator/

import (
	"context"     // Background
	"errors"      // Is, New
	"fmt"         // Sprintf
	"net"         // Listen
	"reflect"     // DeepEqual
	"sync"        // OnceFunc, WaitGroup
	"sync/atomic" // Bool, Int64
	"testing"     // T
	"time"        // NewTicker, Now, Since, Sleep

	"google.golang.org/grpc" // NewServer

	"vektordeposu/dugum"  // Sunucu, BellekDepo
	"vektordeposu/kumepb" // RegisterDugumServer, UyeOlIstek
	"vektordeposu/vektor" // Kodla, Boyut, Sonuc
)

var arkaplan = context.Background()

// denemeDepo, hazır BellekDepo'yu sarıyor. Testin isteğine göre hata veriyor,
// yavaş çalışıyor ya da donmuş gibi bekliyor.
type denemeDepo struct {
	*dugum.BellekDepo
	hatali  atomic.Bool  // Kaydet hata versin
	donuk   atomic.Bool  // hiçbir isteğe zamanında cevap vermesin
	gecikme atomic.Int64 // Kaydet bu kadar (ns) beklesin
}

func (d *denemeDepo) bekle() {
	if d.donuk.Load() {
		time.Sleep(4 * time.Second) // bütün zaman aşımlarından uzun
	}
}

func (d *denemeDepo) Kaydet(id uint64, metin string, v []byte) error {
	d.bekle()
	time.Sleep(time.Duration(d.gecikme.Load()))
	if d.hatali.Load() {
		return errors.New("deneme: disk hatası")
	}
	return d.BellekDepo.Kaydet(id, metin, v)
}

func (d *denemeDepo) Getir(id uint64) (string, bool, error) {
	d.bekle()
	return d.BellekDepo.Getir(id)
}

func (d *denemeDepo) Ara(s []float32, k int) ([]vektor.Sonuc, error) {
	d.bekle()
	return d.BellekDepo.Ara(s, k)
}

// denemeKume, testin içinde çalışan küçük bir kümedir.
type denemeKume struct {
	t      *testing.T
	kume   *Kume
	y      *ShardYerlesim
	depo   map[uint32]*denemeDepo
	sunucu map[uint32]*grpc.Server
	atisi  map[uint32]func() // düğümün kalp atışını durdurur
}

func kumeAc(t *testing.T, n, r int) *denemeKume {
	t.Helper()
	klasor := t.TempDir()
	kume, err := YeniKume(klasor)
	if err != nil {
		t.Fatal(err)
	}
	y, err := YeniShardYerlesim(kume, r, klasor)
	if err != nil {
		t.Fatal(err)
	}
	k := &denemeKume{t: t, kume: kume, y: y, depo: map[uint32]*denemeDepo{},
		sunucu: map[uint32]*grpc.Server{}, atisi: map[uint32]func(){}}
	for range n {
		k.dugumEkle()
	}
	t.Cleanup(func() {
		for id := range k.sunucu {
			k.oldur(id)
		}
	})
	return k
}

// dugumEkle, yeni bir düğüm açıp kümeye katıyor ve kimliğini döndürüyor.
func (k *denemeKume) dugumEkle() uint32 {
	k.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		k.t.Fatal(err)
	}
	d := &denemeDepo{BellekDepo: dugum.YeniBellekDepo()}
	s := grpc.NewServer()
	kumepb.RegisterDugumServer(s, &dugum.Sunucu{Depo: d})
	go s.Serve(ln)
	c, err := k.kume.UyeOl(arkaplan, &kumepb.UyeOlIstek{Adres: ln.Addr().String()})
	if err != nil {
		k.t.Fatal(err)
	}
	k.depo[c.DugumId], k.sunucu[c.DugumId] = d, s
	k.atisi[c.DugumId] = k.kalpAtisiBaslat(c.DugumId, d)
	return c.DugumId
}

// kalpAtisiBaslat, gerçek düğüm gibi düzenli kalp atışı gönderiyor. Yoksa 6 saniyeden
// uzun süren testlerde bütün düğümler OLU sayılır. Dönen fonksiyon atışı durduruyor
// ve son atışın bitmesini bekliyor; birden çok kez çağrılabilir.
func (k *denemeKume) kalpAtisiBaslat(id uint32, d *denemeDepo) func() {
	dur, bitti := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(bitti)
		saat := time.NewTicker(time.Second)
		defer saat.Stop()
		for {
			select {
			case <-dur:
				return
			case <-saat.C:
				k.kume.KalpAtisi(arkaplan, &kumepb.KalpAtisiIstek{DugumId: id, KayitSayisi: uint64(d.Sayi())})
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(dur)
		<-bitti
	})
}

// oldur, düğümün sunucusunu ve kalp atışını kapatıyor. Küme bunu hemen fark etmiyor:
// gerçekte de kill -9'dan sonra düğüm 6 saniye daha CANLI görünür.
func (k *denemeKume) oldur(id uint32) {
	k.atisi[id]()
	k.sunucu[id].Stop()
}

// oluSay, düğümü 6 saniye beklemeden OLU yapıyor. Kalp atışını da durduruyor, yoksa
// sonraki atış düğümü yeniden CANLI yapardı.
func (k *denemeKume) oluSay(id uint32) {
	k.atisi[id]()
	k.kume.mu.Lock()
	k.kume.uyeler[id].Canli = false
	k.kume.mu.Unlock()
}

// denemeVektoru, id'ye göre hep aynı çıkan birim uzunlukta bir vektör üretiyor.
func denemeVektoru(id uint64) []byte {
	v := make([]float32, vektor.Boyut)
	v[karistir(id)%vektor.Boyut] = 0.6
	v[(karistir(id)%vektor.Boyut+1+karistir(id+7)%(vektor.Boyut-1))%vektor.Boyut] = 0.8
	return vektor.Kodla(v)
}

func denemeMetni(id uint64) string { return fmt.Sprintf("kayıt %d", id) }

func (k *denemeKume) ekle(id uint64) error {
	return k.y.Ekle(arkaplan, id, denemeMetni(id), denemeVektoru(id))
}

// hepsiniEkle, ilk..son arasındaki id'leri 8 goroutine ile ekliyor.
func (k *denemeKume) hepsiniEkle(ilk, son uint64) {
	k.t.Helper()
	var sira atomic.Uint64
	sira.Store(ilk - 1)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for id := sira.Add(1); id <= son; id = sira.Add(1) {
				if err := k.ekle(id); err != nil {
					k.t.Errorf("ADD %d: %v", id, err)
				}
			}
		})
	}
	wg.Wait()
}

func (k *denemeKume) hepsiniOku(ilk, son uint64) {
	k.t.Helper()
	for id := ilk; id <= son; id++ {
		if m, err := k.y.Getir(arkaplan, id); err != nil || m != denemeMetni(id) {
			k.t.Fatalf("GET %d = %q, %v", id, m, err)
		}
	}
}

// TestDagilimHesabi: 3–9 düğümde 10.000 kaydın dağılımı ±%20 içinde mi (6.1)?
// Düğüm açmadan yalnızca haritayı hesaplıyor, bu yüzden çok hızlı.
func TestDagilimHesabi(t *testing.T) {
	const kayit, r = 10_000, 2
	for n := 3; n <= 9; n++ {
		var uyeler []Uye
		for i := 1; i <= n; i++ {
			uyeler = append(uyeler, Uye{ID: uint32(i), Canli: true})
		}
		sayi := map[uint32]int{}
		for id := uint64(1_000_000); id < 1_000_000+kayit; id++ {
			for _, u := range dugumSirasi(shardNo(id), uyeler)[:r] {
				sayi[u.ID]++
			}
		}
		ort := float64(kayit*r) / float64(n)
		enAz, enCok := kayit, 0
		for _, u := range uyeler {
			enAz, enCok = min(enAz, sayi[u.ID]), max(enCok, sayi[u.ID])
		}
		t.Logf("%d düğüm: ortalama %.0f, en az %d (%%%.1f), en çok %d (%%%.1f)", n, ort,
			enAz, 100*(float64(enAz)/ort-1), enCok, 100*(float64(enCok)/ort-1))
		if float64(enAz) < 0.8*ort || float64(enCok) > 1.2*ort {
			t.Errorf("%d düğümde dağılım ±%%20 dışında: %v", n, sayi)
		}
	}
}

// TestHaritaAzDegisir: düğüm ölünce yalnızca onun shard'ları yer değiştirmeli.
func TestHaritaAzDegisir(t *testing.T) {
	bes := []Uye{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}, {ID: 5}}
	ucsuz := []Uye{{ID: 1}, {ID: 2}, {ID: 4}, {ID: 5}} // dugum-3 öldü
	for s := range uint64(shardSayisi) {
		var kalan []Uye
		for _, u := range dugumSirasi(s, bes) {
			if u.ID != 3 {
				kalan = append(kalan, u)
			}
		}
		if !reflect.DeepEqual(kalan, dugumSirasi(s, ucsuz)) {
			t.Fatalf("shard %d: diğer düğümlerin sırası da değişti", s)
		}
	}
}

// TestT1: R=2, 5 düğüm, 10.000 ADD. Hepsi OK olmalı, dağılım ±%20 içinde kalmalı.
func TestT1(t *testing.T) {
	k := kumeAc(t, 5, 2)
	k.hepsiniEkle(1, 10_000)
	toplam := 0
	for id := uint32(1); id <= 5; id++ {
		n := k.depo[id].Sayi()
		toplam += n
		t.Logf("dugum-%d: %d kayıt", id, n)
		if n < 3200 || n > 4800 { // ortalama 4000
			t.Errorf("dugum-%d dengesiz: %d", id, n)
		}
	}
	if toplam != 20_000 || k.y.Toplam() != 10_000 {
		t.Errorf("kopya toplamı %d (20000 olmalı), katalog %d (10000 olmalı)", toplam, k.y.Toplam())
	}
}

// TestAyniIdIkinciKez: kayıtlı id tekrar gelirse ErrVar, eski metin değişmemeli.
func TestAyniIdIkinciKez(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 1)
	if err := k.y.Ekle(arkaplan, 1, "başka", denemeVektoru(2)); !errors.Is(err, ErrVar) {
		t.Fatalf("ErrVar bekleniyordu: %v", err)
	}
	k.hepsiniOku(1, 1)
}

// TestParalelKaydet: her düğüm 300 ms sürerken 3 kopya 900 ms değil ~300 ms sürmeli.
func TestParalelKaydet(t *testing.T) {
	k := kumeAc(t, 3, 3)
	for _, d := range k.depo {
		d.gecikme.Store(int64(300 * time.Millisecond))
	}
	basla := time.Now()
	if err := k.ekle(1); err != nil {
		t.Fatal(err)
	}
	if s := time.Since(basla); s > 600*time.Millisecond {
		t.Errorf("Kaydet'ler sırayla yapılmış gibi: %v", s)
	}
}

// TestYedekDugum: bir düğüm yazamıyor, bir düğüm ölü ama hâlâ CANLI görünüyor.
// Bütün ADD'ler kalan üç düğümle yine 2 kopya olarak başarılı olmalı.
func TestYedekDugum(t *testing.T) {
	k := kumeAc(t, 5, 2)
	k.depo[1].hatali.Store(true)
	k.oldur(2)
	k.hepsiniEkle(1, 300)
	if n := k.depo[3].Sayi() + k.depo[4].Sayi() + k.depo[5].Sayi(); n != 600 {
		t.Errorf("3 sağlam düğümde %d kopya var, 600 olmalı", n)
	}
	k.hepsiniOku(1, 300)
}

// TestYetersizKopya: R onay toplanamazsa hata dönmeli ve yarım kopya hiçbir yerde
// görünmemeli. Düğüm düzelince aynı ADD başarılı olmalı.
func TestYetersizKopya(t *testing.T) {
	k := kumeAc(t, 2, 2)
	k.depo[1].hatali.Store(true)
	if err := k.ekle(1); !errors.Is(err, ErrYetersizKopya) {
		t.Fatalf("ErrYetersizKopya bekleniyordu: %v", err)
	}
	if k.depo[2].Sayi() != 1 {
		t.Fatal("test yarım kopya oluşturamadı")
	}
	if _, err := k.y.Getir(arkaplan, 1); !errors.Is(err, ErrBulunamadi) {
		t.Errorf("yarım kayıt GET'te göründü: %v", err)
	}
	if s, _, _, _ := k.y.Sor(arkaplan, denemeVektoru(1), 10); len(s) != 0 {
		t.Errorf("yarım kayıt ASK'te göründü: %v", s)
	}
	k.depo[1].hatali.Store(false)
	k.hepsiniEkle(1, 1)
	k.hepsiniOku(1, 1)

	k.oluSay(2)
	if err := k.ekle(2); !errors.Is(err, ErrYetersizKopya) {
		t.Errorf("tek canlı düğümle R=2 yazılamamalıydı: %v", err)
	}
}

// TestEskiMetinOnaylanmaz: yarım kalmış bir ADD'den kalan eski metin, aynı id ile
// gelen yeni ADD'nin kopyası sayılmamalı (dugumeYaz'daki kontrol).
func TestEskiMetinOnaylanmaz(t *testing.T) {
	k := kumeAc(t, 3, 2)
	ilk := dugumSirasi(shardNo(5), k.kume.CanliUyeler())[0].ID
	k.depo[ilk].Kaydet(5, "elma", denemeVektoru(99))
	if err := k.y.Ekle(arkaplan, 5, "armut", denemeVektoru(5)); err != nil {
		t.Fatal(err)
	}
	if m, err := k.y.Getir(arkaplan, 5); m != "armut" {
		t.Errorf("GET 5 = %q, %v", m, err)
	}
	s, _, _, _ := k.y.Sor(arkaplan, denemeVektoru(99), 1)
	if len(s) != 1 || s[0].Metin != "armut" {
		t.Errorf("ASK eski metni döndürdü: %v", s)
	}
}

// TestDugumOlunceAyniCevap: T2'nin küçük hali. Bir düğüm ölünce bütün GET'ler
// doğru, 20 sorunun ASK 10 sonuçları öncekiyle aynı olmalı.
func TestDugumOlunceAyniCevap(t *testing.T) {
	k := kumeAc(t, 5, 2)
	k.hepsiniEkle(1, 1000)
	sor := func(i uint64) ([]vektor.Sonuc, int, int) {
		s, c, n, err := k.y.Sor(arkaplan, denemeVektoru(i*31), 10)
		if err != nil {
			t.Fatal(err)
		}
		return s, c, n
	}
	once := map[uint64][]vektor.Sonuc{}
	for i := uint64(1); i <= 20; i++ {
		s, c, n := sor(i)
		tekrar := map[uint64]bool{}
		for _, x := range s {
			if tekrar[x.ID] {
				t.Fatalf("id %d iki kez geldi", x.ID)
			}
			tekrar[x.ID] = true
		}
		if len(s) != 10 || c != 5 || n != 5 {
			t.Fatalf("%d sonuç, %d/%d", len(s), c, n)
		}
		once[i] = s
	}

	k.oldur(3) // henüz CANLI görünüyor: cevap 4/5
	k.hepsiniOku(1, 1000)
	for i := uint64(1); i <= 20; i++ {
		if s, c, n := sor(i); c != 4 || n != 5 || !reflect.DeepEqual(s, once[i]) {
			t.Fatalf("soru %d: sonuç değişti ya da sayı yanlış (%d/%d)", i, c, n)
		}
	}
	k.oluSay(3) // 6 saniye geçti: artık yalnızca 4 düğüme soruluyor
	if s, c, n := sor(1); c != 4 || n != 4 || !reflect.DeepEqual(s, once[1]) {
		t.Errorf("OLU sayıldıktan sonra %d/%d", c, n)
	}
}

// TestGetirHatalari: olmayan id ErrBulunamadi, bütün kopyaları ölü id ErrErisilemez.
func TestGetirHatalari(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 1)
	if _, err := k.y.Getir(arkaplan, 42); !errors.Is(err, ErrBulunamadi) {
		t.Errorf("ErrBulunamadi bekleniyordu: %v", err)
	}
	for _, d := range k.y.katalog[1] {
		k.oldur(d)
	}
	if _, err := k.y.Getir(arkaplan, 1); !errors.Is(err, ErrErisilemez) {
		t.Errorf("ErrErisilemez bekleniyordu: %v", err)
	}
}

// TestDonmusDugum: cevap vermeyen bir düğüm sorguyu en fazla 2 sn, okumayı en
// fazla 1 sn bekletmeli.
func TestDonmusDugum(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 50)
	donuk := k.y.katalog[1][0] // 1 numaralı kaydın ilk denenecek kopyası
	k.depo[donuk].donuk.Store(true)

	basla := time.Now()
	s, c, n, err := k.y.Sor(arkaplan, denemeVektoru(1), 10)
	if sure := time.Since(basla); err != nil || len(s) != 10 || c != 2 || n != 3 || sure > 2500*time.Millisecond {
		t.Errorf("ASK: %d sonuç, %d/%d, %v, %v", len(s), c, n, sure, err)
	}
	basla = time.Now()
	k.hepsiniOku(1, 1)
	if sure := time.Since(basla); sure > 1500*time.Millisecond {
		t.Errorf("GET çok bekledi: %v", sure)
	}
}

// TestYarimKopyalarSonucuEksiltmez: soruya çok benzeyen ama katalogda olmayan
// kopyalar sonuçta görünmemeli, geçerli kayıtların yerini de kapmamalı.
func TestYarimKopyalarSonucuEksiltmez(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 100)
	once, _, _, _ := k.y.Sor(arkaplan, denemeVektoru(1), 10)
	for id := uint64(1000); id < 1015; id++ {
		for _, d := range k.depo {
			d.Kaydet(id, "yarım", denemeVektoru(1))
		}
	}
	sonra, _, _, _ := k.y.Sor(arkaplan, denemeVektoru(1), 10)
	if !reflect.DeepEqual(once, sonra) {
		t.Errorf("sonuç değişti:\nönce  %v\nsonra %v", once, sonra)
	}
}

// TestYeniDugum: sonradan katılan düğüm yeni kayıtlardan pay almalı, eski
// kayıtlar okunmaya devam etmeli.
func TestYeniDugum(t *testing.T) {
	k := kumeAc(t, 3, 2)
	k.hepsiniEkle(1, 500)
	yeni := k.dugumEkle()
	k.hepsiniEkle(501, 1500)
	// 1000 yeni kayıt × 2 kopya / 4 düğüm = 500 beklenir
	if n := k.depo[yeni].Sayi(); n < 400 || n > 600 {
		t.Errorf("yeni düğüm %d kayıt aldı, 500 civarı olmalı", n)
	}
	k.hepsiniOku(1, 1500)
}
