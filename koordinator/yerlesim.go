package koordinator

import (
	"context" // Context, WithTimeout
	"errors"  // New
	"fmt"     // Errorf
	"log"     // Printf
	"slices"  // Contains
	"sort"    // Slice
	"sync"    // RWMutex, WaitGroup
	"time"    // Second

	"vektordeposu/kumepb" // KaydetIstek, GetirIstek, AraIstek
	"vektordeposu/vektor" // Sonuc, EnIyiK
)

// Yerlesim, kayıtların hangi düğümlerde saklanacağına karar veren ve kayıtları
// o düğümlerden geri toplayan katmandır. İstemci sunucusu (sunucu.go) yalnızca
// bu arayüzü kullanmaktadır; kume.conf'taki YERLESIM değeriyle seçilmektedir:
//
//	YERLESIM=basit   BasitYerlesim (basit_yerlesim.go): hazır, geçici
//	YERLESIM=shard   ShardYerlesim (aşağıda): ★ sizin yazacağınız
type Yerlesim interface {
	// Ekle, kaydı R düğüme yazmaktadır. nil döndüyse kayıt R düğümde fsync ile
	// yazılmış ve katalog da diske fsync ile yazılmıştır ("OK bir sözdür").
	// Hatalar: ErrVar, ErrYetersizKopya.
	Ekle(ctx context.Context, id uint64, metin string, v []byte) error

	// Getir, kaydın metnini kopyaların bulunduğu düğümlerden okumaktadır.
	// Hatalar: ErrBulunamadi (katalogda yok), ErrErisilemez (bütün kopyalar ölü).
	Getir(ctx context.Context, id uint64) (string, error)

	// Sor, soru vektörüne en yakın k kaydı bulmaktadır. cevapVeren/sorgulanan,
	// istemciye "RESULTS n 4/5" biçiminde bildirilmektedir.
	Sor(ctx context.Context, v []byte, k int) (sonuclar []vektor.Sonuc, cevapVeren, sorgulanan int, err error)

	// Toplam, katalogdaki kayıt sayısıdır (STATS çıktısının TOPLAM satırı).
	Toplam() int
}

var (
	ErrVar           = errors.New("VAR")
	ErrYetersizKopya = errors.New("YETERSIZ_KOPYA")
	ErrBulunamadi    = errors.New("NOT_FOUND")
	ErrErisilemez    = errors.New("ERISILEMEZ")
	ErrYapilmadi     = errors.New("henüz yazılmadı")
)

// ★★★ BURADAN SONRASI SİZİN YAZACAĞINIZ KISIMDIR (Görev B: shard koordinasyonu) ★★★
//
// ShardYerlesim, kayıtları shard'lara bölmekte ve her shard'ı R düğümde
// saklamaktadır. Ayrıntılar ödev dokümanının "Görev B" bölümündedir. Özet:
//
//   - Shard haritası: hangi shard hangi düğümlerde? Shard sayısını, id → shard
//     eşlemesini ve yeni katılan düğümlerin nasıl kullanılacağını kurgulayınız.
//     Yük dengesi ölçütü: 10.000 ADD sonrasında her düğümdeki kayıt sayısı
//     ortalamanın ±%20'si içinde olmalıdır.
//   - Ekle: id katalogda varsa ErrVar. Aynı id için eşzamanlı iki Ekle'den yalnızca
//     biri başarılı olmalıdır. R düğüme Kaydet isteklerini PARALEL gönderiniz
//     (zaman aşımı 3 sn); başarısız olanların yerine başka canlı düğüm deneyiniz.
//     R onay toplanamazsa ErrYetersizKopya. R onay geldiyse katalog.log'a ekleyiniz
//     → fsync → nil.
//   - Katalog: katalog.log yalnızca sona ekleme ile yazılmaktadır, biçimi sizin
//     tasarımınızdır. Koordinatör kill -9 ile öldürülüp yeniden başlatıldığında
//     katalog diskten yüklenmelidir. Katalogda olmayan bir id, bir düğümde bulunsa
//     bile hiçbir cevapta görünmemelidir.
//   - Getir: kopyaları sırayla deneyiniz (canlılar önce, her biri 1 sn zaman aşımı).
//     Hiçbiri cevap vermezse ErrErisilemez.
//   - Sor: bütün canlı düğümlere PARALEL sorunuz (zaman aşımı 2 sn), sonuçları
//     birleştiriniz, aynı id'yi bir kez sayınız, katalogda olmayanları atınız,
//     en iyi k taneyi döndürünüz (vektor.EnIyiK hazırdır).
//
// Düğümlerin listesi ve onlara gRPC istemcisi kume.go'dadır:
// kume.CanliUyeler(), kume.Uye(id), kume.Istemci(id).

// ---------------------------------------------------------------------------
// BU DOSYANIN BİZİM YAZDIĞIMIZ KISMI
//
// Ne eksikti? Hazır gelen BasitYerlesim her kaydı rastgele TEK düğüme yazıyordu.
// O düğüm ölünce kayıt okunamıyordu, donmuş bir düğüm de bütün aramayı
// bekletiyordu. Buradaki ShardYerlesim bunları düzeltiyor.
//
// Dosyadaki sıra:
//  1. Ayarlar ve ShardYerlesim yapısı
//  2. Shard haritası: bir kayıt hangi düğümlere gider?    (Görev 3)
//  3. Ekle:  kaydı R düğüme paralel yazma, yedek düğüm    (Görev 3)
//  4. Getir: kopyaları sırayla deneme                     (Görev 3)
//  5. Sor:   bütün düğümlere paralel sorma, birleştirme   (Görev 3)
//  6. Katalog: şimdilik yalnızca bellekte                 (TODO, Görev 4)
//
// Diğer dosyalarla bağı:
//   - sunucu.go       ADD → Ekle, GET → Getir, ASK/ANSWER → Sor, STATS → Toplam
//   - kume.go         düğüm listesini ve düğümlere gRPC istemcisini veriyor
//   - dugum/sunucu.go gönderdiğimiz Kaydet, Getir, Ara isteklerini karşılıyor
//   - vektor.go       EnIyiK: sonuçları skora göre sıralayıp ilk k taneyi alıyor
//   - cmd/koordinator YERLESIM=shard ise YeniShardYerlesim'i çağırıyor
// ---------------------------------------------------------------------------

// ==================== 1. Ayarlar ve yapı ====================

const (
	// shardSayisi sabittir, düğüm sayısı değişse de değişmez. Düğüm sayısından
	// çok büyük seçtik: her düğüme yüzlerce shard düşünce küçük şans farkları
	// birbirini götürüyor ve yük dengeli dağılıyor.
	shardSayisi = 4096

	// Ödev metnindeki zaman aşımları (6.2, 6.4 ve 6.5).
	kaydetSuresi = 3 * time.Second
	getirSuresi  = 1 * time.Second
	sorSuresi    = 2 * time.Second

	// Sor, düğümlerden k yerine k+aramaFazlasi sonuç ister. Nedeni Sor'un üstünde.
	aramaFazlasi = 20
	// Düğüm bir aramada en fazla 100 sonuç veriyor (dugum/sunucu.go).
	enCokK = 100
)

type ShardYerlesim struct {
	kume  *Kume
	kopya int    // R
	veri  string // katalog.log'un klasörü

	// katalog: id → kaydın kopyalarının durduğu düğümler. Bir kayıt ancak burada
	// varsa "var" sayılır. mu bu haritayı korur, çünkü sunucu.go her istemci için
	// ayrı goroutine açıyor. Kilidi yalnızca haritaya bakarken tutuyoruz, ağdan
	// cevap beklerken tutmuyoruz. Yoksa yavaş bir düğüm herkesi bekletirdi.
	mu      sync.RWMutex
	katalog map[uint64][]uint32
}

// YeniShardYerlesim, katalogu diskten yükleyip yerleşimi hazırlamaktadır.
func YeniShardYerlesim(kume *Kume, kopya int, veri string) (*ShardYerlesim, error) {
	if kopya < 1 {
		return nil, fmt.Errorf("KOPYA en az 1 olmalıdır, verilen: %d", kopya)
	}
	y := &ShardYerlesim{kume: kume, kopya: kopya, veri: veri, katalog: map[uint64][]uint32{}}
	if err := y.katalogYukle(); err != nil {
		return nil, err
	}
	return y, nil
}

// ==================== 2. Shard haritası ====================
//
// İki adım var:
//
//	id → shard        karistir(id) % 4096
//	shard → düğümler  her düğüme o shard için bir puan hesaplanır, puanı en
//	                  yüksek R canlı düğüm seçilir
//
// İkinci adımın adı "rendezvous hashing". Haritayı tablo olarak saklamıyoruz,
// çünkü aynı shard ve aynı düğüm her zaman aynı puanı veriyor. Koordinatör
// yeniden başlayınca aynı harita kendiliğinden çıkıyor. Hesap için gereken düğüm
// kimlikleri zaten uyeler.txt dosyasında duruyor (kume.go).
//
// Neden "shard % düğüm sayısı" değil? Orada düğüm sayısı değişince neredeyse
// bütün shard'ların yeri değişir. Burada ise:
//   - Düğüm ölürse yalnızca onun shard'ları sıradaki düğüme geçer.
//   - Düğüm katılırsa yalnızca puanı en yüksek çıktığı shard'ları alır.
//
// Harita YENİ kayıtların yerini belirler. Eski kayıtlar taşınmaz (ödevde kapsam
// dışı). Onların yeri katalogda yazdığı için yine bulunurlar.

// karistir, bir sayıyı rastgele görünen başka bir sayıya çevirir (splitmix64
// yöntemi). Aynı giriş hep aynı çıkışı verir. Ardışık ya da hep çift gelen id'ler
// böylece belli shard'larda yığılmaz.
func karistir(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// shardNo, kaydın hangi shard'a ait olduğunu bulur.
func shardNo(id uint64) uint64 {
	return karistir(id) % shardSayisi
}

// dugumSirasi, düğümleri verilen shard için tercih sırasına dizer. İlk R düğüm
// shard'ın asıl yeridir, sonrakiler sırayla yedektir.
func dugumSirasi(shard uint64, uyeler []Uye) []Uye {
	// Shard ve düğüm numarasını tek sayıda birleştiriyoruz: üst 32 bit shard,
	// alt 32 bit düğüm. Böylece her (shard, düğüm) çiftinin puanı ayrı oluyor.
	puan := func(u Uye) uint64 { return karistir(shard<<32 | uint64(u.ID)) }

	sirali := slices.Clone(uyeler) // gelen listeyi bozmamak için kopyası
	sort.Slice(sirali, func(i, j int) bool { return puan(sirali[i]) > puan(sirali[j]) })
	return sirali
}

// ==================== 3. Ekle (ADD) ====================

// Ekle'nin adımları:
//  1. id katalogda varsa ErrVar.
//  2. Canlı düğümler shard'a göre sıraya dizilir.
//  3. İlk R düğüme AYNI ANDA yazılır. Sırayla yazsaydık süreler toplanırdı.
//  4. Başarısız olan her düğümün yerine sıradaki yedek denenir.
//  5. R onay geldiyse kayıt kataloga yazılır ve nil (OK) dönülür.
//
// R onay toplanamazsa kayıt kataloga girmez. Bir iki düğümde kopyası kalmış
// olabilir, ama katalogda olmadığı için hiçbir cevapta görünmez.
func (y *ShardYerlesim) Ekle(ctx context.Context, id uint64, metin string, v []byte) error {
	if err := y.katalogAyir(id); err != nil {
		return err
	}
	defer y.katalogBirak(id)

	adaylar := dugumSirasi(shardNo(id), y.kume.CanliUyeler())
	if len(adaylar) < y.kopya {
		return ErrYetersizKopya // R farklı canlı düğüm yok, boşuna yazmayalım
	}

	type cevap struct {
		dugum uint32
		err   error
	}
	// Kanalda her adaya yer var, bu yüzden hiçbir goroutine gönderirken takılmaz.
	cevaplar := make(chan cevap, len(adaylar))
	siradaki := 0
	gonder := func() {
		u := adaylar[siradaki]
		siradaki++
		go func() { cevaplar <- cevap{u.ID, y.dugumeYaz(ctx, u.ID, id, metin, v)} }()
	}

	for range y.kopya {
		gonder()
	}
	var yazilan []uint32 // onay veren düğümler
	for bekleyen := y.kopya; bekleyen > 0; bekleyen-- {
		c := <-cevaplar
		if c.err == nil {
			yazilan = append(yazilan, c.dugum)
			continue
		}
		log.Printf("ADD %d: dugum-%d yazamadı: %v", id, c.dugum, c.err)
		if siradaki < len(adaylar) {
			gonder()   // yerine sıradaki yedek düğüm
			bekleyen++ // onun cevabını da bekleyeceğiz
		}
	}
	if len(yazilan) < y.kopya {
		return ErrYetersizKopya
	}
	return y.katalogEkle(id, yazilan)
}

// dugumeYaz, kaydı tek bir düğüme yazar. Kaydet ve ardından gelen kontrol
// birlikte en fazla 3 saniye sürebilir.
//
// Neden yazdıktan sonra Getir ile bakıyoruz? Düğüm, elinde olan bir id tekrar
// gelirse yazmadan "tamam" diyor (idempotent). Şöyle bir durum olabilir:
//
//	ADD 5 elma   → yalnızca bir düğüme yazılabildi, istemci ERROR aldı
//	ADD 5 armut  → o düğüm "tamam" dedi ama elinde hâlâ "elma" var
//
// Kontrol etmesek istemciye OK deyip sonra yanlış metni döndürürdük. Metin
// farklıysa bu düğümü başarısız sayıyoruz, Ekle yedeğe geçiyor.
func (y *ShardYerlesim) dugumeYaz(ctx context.Context, dugumID uint32, id uint64, metin string, v []byte) error {
	c, err := y.kume.Istemci(dugumID)
	if err != nil {
		return err
	}
	ctx, iptal := context.WithTimeout(ctx, kaydetSuresi)
	defer iptal()
	if _, err := c.Kaydet(ctx, &kumepb.KaydetIstek{Id: id, Metin: metin, Vektor: v}); err != nil {
		return err
	}
	g, err := c.Getir(ctx, &kumepb.GetirIstek{Id: id})
	if err != nil {
		return err
	}
	if !g.Bulundu || g.Metin != metin {
		return errors.New("düğümde bu id ile başka bir metin var")
	}
	return nil
}

// ==================== 4. Getir (GET) ====================

// Getir, kaydın kopyalarını sırayla dener ve ilk bulduğu metni döndürür. Bir
// düğüm ölmüşse ya da 1 saniyede cevap vermezse sıradaki kopyaya geçer.
//
// Önce CANLI düğümleri deniyoruz ki ölü düğümü beklemeyelim. OLU görünenleri de
// sona ekliyoruz, çünkü düğüm az önce geri dönmüş ama kalp atışı henüz
// gelmemiş olabilir.
func (y *ShardYerlesim) Getir(ctx context.Context, id uint64) (string, error) {
	y.mu.RLock()
	kopyalar, var_ := y.katalog[id]
	y.mu.RUnlock()
	if !var_ {
		return "", ErrBulunamadi
	}

	var canlilar, oluler []uint32
	for _, d := range kopyalar {
		if u, ok := y.kume.Uye(d); ok && u.Canli {
			canlilar = append(canlilar, d)
		} else {
			oluler = append(oluler, d)
		}
	}
	for _, d := range append(canlilar, oluler...) {
		if metin, ok := y.dugumdenOku(ctx, d, id); ok {
			return metin, nil
		}
	}
	return "", ErrErisilemez
}

// dugumdenOku, metni tek bir düğümden ister. Ayrı fonksiyon olmasının nedeni
// defer: iptal() döngünün sonunda değil, her denemenin sonunda çalışıyor.
func (y *ShardYerlesim) dugumdenOku(ctx context.Context, dugumID uint32, id uint64) (string, bool) {
	c, err := y.kume.Istemci(dugumID)
	if err != nil {
		return "", false
	}
	ctx, iptal := context.WithTimeout(ctx, getirSuresi)
	defer iptal()
	g, err := c.Getir(ctx, &kumepb.GetirIstek{Id: id})
	if err != nil || !g.Bulundu {
		return "", false
	}
	return g.Metin, true
}

// ==================== 5. Sor (ASK) ====================

// Sor, soruyu bütün canlı düğümlere aynı anda gönderir (scatter), gelen
// sonuçları tek listede birleştirir (gather).
//
// Neden bütün düğümler? En yakın kayıtların hangi shard'da olduğunu önceden
// bilemeyiz. Her düğüm kendi en iyilerini verir, genel en iyi k bunların
// içindedir.
//
// Birleştirirken iki şeyi ayıklıyoruz:
//   - Tekrarlar: R kopya olduğu için aynı kayıt birden fazla düğümden gelir.
//   - Geçersiz kopyalar: katalog "bu kayıt bu düğümde" demiyorsa sonucu
//     atıyoruz. Bunlar yarım kalmış ADD'lerden kalan kopyalardır.
//
// Neden k'dan fazla istiyoruz? Geçersiz kopyalar düğümün ilk k sonucuna girip
// geçerli bir kaydı dışarıda bırakabilir. 20 fazla istemek buna pay bırakıyor.
// Bir düğümde ilk sıralara 20'den fazla geçersiz kopya girerse yetmez, ama
// bunlar yalnızca hatalı ADD'lerden kaldığı için çok az olmasını bekliyoruz.
func (y *ShardYerlesim) Sor(ctx context.Context, v []byte, k int) ([]vektor.Sonuc, int, int, error) {
	canlilar := y.kume.CanliUyeler()
	ctx, iptal := context.WithTimeout(ctx, sorSuresi) // süre bütün düğümler için ortak
	defer iptal()

	// Her goroutine yalnızca kendi sırasına yazdığı için burada kilit gerekmiyor.
	// nil kalan sıra "bu düğüm cevap vermedi" demek.
	cevaplar := make([]*kumepb.AraCevap, len(canlilar))
	var wg sync.WaitGroup
	for i, u := range canlilar {
		wg.Go(func() {
			c, err := y.kume.Istemci(u.ID)
			if err != nil {
				return
			}
			a, err := c.Ara(ctx, &kumepb.AraIstek{Vektor: v, K: uint32(min(k+aramaFazlasi, enCokK))})
			if err != nil {
				log.Printf("ASK: dugum-%d cevap vermedi: %v", u.ID, err)
				return
			}
			cevaplar[i] = a
		})
	}
	wg.Wait() // en fazla 2 saniye: süre dolunca bekleyen Ara'lar hata ile döner

	var hepsi []vektor.Sonuc
	goruldu := map[uint64]bool{}
	cevapVeren := 0
	y.mu.RLock()
	for i, a := range cevaplar {
		if a == nil {
			continue
		}
		cevapVeren++
		for _, s := range a.Sonuclar {
			if goruldu[s.Id] || !slices.Contains(y.katalog[s.Id], canlilar[i].ID) {
				continue
			}
			goruldu[s.Id] = true
			hepsi = append(hepsi, vektor.Sonuc{ID: s.Id, Skor: s.Skor, Metin: s.Metin})
		}
	}
	y.mu.RUnlock()
	return vektor.EnIyiK(hepsi, k), cevapVeren, len(canlilar), nil
}

// ==================== 6. Katalog (TODO, Görev 4) ====================
//
// Aşağıdaki fonksiyonlar GEÇİCİDİR. Katalog şimdilik yalnızca bellekte, yani
// koordinatör yeniden başlayınca kayıtlar unutulur ve "OK bir sözdür" kuralı
// henüz tam sağlanmaz. Görev 4 bu fonksiyonların içini dolduracak. Ekle, Getir
// ve Sor'un değişmesi gerekmiyor.

// katalogYukle, açılışta bir kez çağrılır.
//
// TODO (Görev 4): y.veri klasöründeki katalog.log'u okuyup y.katalog'u doldur,
// sondaki yarım kaydı kes.
func (y *ShardYerlesim) katalogYukle() error {
	log.Printf("UYARI: katalog yalnızca bellekte, koordinatör kapanınca kayıtlar unutulur (Görev 4 yazılmadı)")
	return nil
}

// katalogAyir, Ekle'nin başında çağrılır. id kayıtlıysa ErrVar döner.
//
// TODO (Görev 4): aynı id için eşzamanlı iki Ekle'den yalnızca biri geçmeli.
// Şimdilik yalnızca bitmiş kayıtlara bakılıyor, aynı anda gelen iki istek
// buradan birlikte geçebilir.
func (y *ShardYerlesim) katalogAyir(id uint64) error {
	y.mu.RLock()
	defer y.mu.RUnlock()
	if _, var_ := y.katalog[id]; var_ {
		return ErrVar
	}
	return nil
}

// katalogBirak, Ekle biterken (başarılı ya da başarısız) çağrılır.
//
// TODO (Görev 4): katalogAyir'ın ayırdığı id'yi serbest bırak.
func (y *ShardYerlesim) katalogBirak(id uint64) {}

// katalogEkle, R düğüm onay verdikten sonra çağrılır. nil dönerse istemci OK alır.
//
// TODO (Görev 4): belleğe eklemeden ÖNCE katalog.log'a yaz ve fsync yap.
func (y *ShardYerlesim) katalogEkle(id uint64, dugumler []uint32) error {
	y.mu.Lock()
	defer y.mu.Unlock()
	y.katalog[id] = dugumler
	return nil
}

// Toplam, katalogdaki kayıt sayısıdır. Kopyalar ayrı sayılmaz.
func (y *ShardYerlesim) Toplam() int {
	y.mu.RLock()
	defer y.mu.RUnlock()
	return len(y.katalog)
}
