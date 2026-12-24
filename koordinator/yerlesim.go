package koordinator

import (
	"context"         // Context, WithTimeout
	"encoding/binary" // LittleEndian
	"errors"          // New
	"fmt"             // Errorf
	"hash/crc32"      // ChecksumIEEE, Update
	"log"             // Printf
	"os"              // OpenFile, Open, ReadFile
	"path/filepath"   // Join
	"slices"          // Contains, Clone
	"sort"            // Slice
	"sync"            // Mutex, RWMutex, WaitGroup
	"time"            // Second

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
//  6. Katalog: katalog.log, eşzamanlı ADD, kurtarma       (Görev 4)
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

	// Aşağıdakiler Görev 4'ün alanları (6. bölüm).

	// suren: şu anda eklenmekte olan id'ler. Aynı id için gelen ikinci ADD
	// buraya bakıp geri çevrilir. Bunu da mu korur.
	suren map[uint64]bool

	// yazma: katalog.log'a aynı anda tek goroutine yazsın diye. fsync boyunca
	// tutulur. mu'dan ayrı, yoksa her fsync sırasında GET ve ASK de beklerdi.
	// İkisi birden gerekirse sıra hep yazma → mu.
	yazma  sync.Mutex
	dosya  *os.File             // katalog.log
	son    int64                // son sağlam kaydın bittiği bayt
	bozuk  error                // nil değilse kataloga artık yazılmaz
	esitle func(*os.File) error // fsync; yalnızca testler değiştirir
}

// YeniShardYerlesim, katalogu diskten yükleyip yerleşimi hazırlamaktadır.
func YeniShardYerlesim(kume *Kume, kopya int, veri string) (*ShardYerlesim, error) {
	if kopya < 1 {
		return nil, fmt.Errorf("KOPYA en az 1 olmalıdır, verilen: %d", kopya)
	}
	if kopya > enCokKopya {
		return nil, fmt.Errorf("KOPYA en çok %d olabilir, verilen: %d", enCokKopya, kopya)
	}
	y := &ShardYerlesim{kume: kume, kopya: kopya, veri: veri, katalog: map[uint64][]uint32{},
		suren: map[uint64]bool{}, esitle: (*os.File).Sync}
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

// ==================== 6. Katalog (Görev 4) ====================
//
// Ne eksikti? Katalog yalnızca bellekteydi. Koordinatör kapanınca hangi kaydın
// hangi düğümde olduğu unutuluyordu. Aynı id'yi aynı anda ekleyen iki istemcinin
// ikisi de OK alabiliyordu.
//
// Ne yazdık?
//
//	katalogYukle   açılışta katalog.log'u okur, sondaki yarım kaydı keser
//	katalogAyir    id kayıtlıysa ya da şu anda ekleniyorsa ErrVar döner
//	katalogBirak   ayrılan id'yi serbest bırakır
//	katalogEkle    katalog.log'a yazar → fsync → belleğe ekler
//
// Bir ADD'nin yolu (Ekle, 3. bölüm):
//
//	katalogAyir → R düğüme Kaydet → katalogEkle → OK
//	                                     └ hata olsa da en sonda katalogBirak
//
// DOSYA BİÇİMİ. Kayıtlar arka arkaya durur, sayılar little-endian'dır:
//
//	[id: uint64][adet: uint32][crc32: uint32][adet × düğüm kimliği: uint32]
//
// R=2 iken bir kayıt 16 + 2×4 = 24 bayttır. crc32, kendisi dışındaki bütün
// baytları kapsar. Yarım yazılmış ya da bozulmuş kaydı bununla anlıyoruz.
//
// Shard haritasını dosyaya yazmıyoruz: aynı düğüm kimliklerinden her zaman aynı
// harita hesaplanıyor (2. bölüm), kimlikler de uyeler.txt'de duruyor. Kaydın
// gerçekte yazıldığı düğümler ise haritadakinden farklı olabilir (yedek düğüm
// kullanılmışsa). Onları bu yüzden her kayıtta saklıyoruz.

const (
	katalogBaslikBoyu = 8 + 4 + 4 // id + adet + crc32

	// enCokKopya, bir kayıtta en fazla kaç düğüm olabileceğidir. Bozuk bir
	// başlıkta adet alanı milyarlar okunabilir, bu sınır onu yakalar.
	enCokKopya = 255
)

// katalogKodla, bir kaydı dosyadaki baytlarına çevirir. Bütün kayıt tek dilimde
// olduğu için tek write yeterli oluyor.
func katalogKodla(id uint64, dugumler []uint32) []byte {
	b := make([]byte, katalogBaslikBoyu, katalogBaslikBoyu+4*len(dugumler))
	binary.LittleEndian.PutUint64(b[0:], id)
	binary.LittleEndian.PutUint32(b[8:], uint32(len(dugumler)))
	for _, d := range dugumler {
		b = binary.LittleEndian.AppendUint32(b, d)
	}
	binary.LittleEndian.PutUint32(b[12:], katalogCRC(b))
	return b
}

// katalogCRC, kaydın crc32 alanı (12-15. baytlar) dışındaki baytlarını özetler.
func katalogCRC(kayit []byte) uint32 {
	return crc32.Update(crc32.ChecksumIEEE(kayit[:12]), crc32.IEEETable, kayit[katalogBaslikBoyu:])
}

// katalogCoz, b'nin başındaki kaydı çözer. boy, kaydın bayt uzunluğudur. Kayıt
// yarım ya da bozuksa saglam=false döner.
func katalogCoz(b []byte) (id uint64, dugumler []uint32, boy int, saglam bool) {
	if len(b) < katalogBaslikBoyu {
		return 0, nil, 0, false // başlık yarım
	}
	adet := binary.LittleEndian.Uint32(b[8:])
	if adet == 0 || adet > enCokKopya {
		return 0, nil, 0, false
	}
	boy = katalogBaslikBoyu + 4*int(adet)
	if len(b) < boy {
		return 0, nil, 0, false // düğüm listesi yarım
	}
	if katalogCRC(b[:boy]) != binary.LittleEndian.Uint32(b[12:]) {
		return 0, nil, 0, false // baytlar değişmiş
	}
	for i := range int(adet) {
		dugumler = append(dugumler, binary.LittleEndian.Uint32(b[katalogBaslikBoyu+4*i:]))
	}
	return binary.LittleEndian.Uint64(b), dugumler, boy, true
}

// katalogYukle, açılışta bir kez çağrılır (YeniShardYerlesim). katalog.log'u
// açar, y.katalog'u doldurur ve yarım kalan son kaydı keser.
//
// Son kayıt neden yarım kalabilir? Koordinatör tam write ya da fsync sırasında
// ölmüş olabilir. O kayda henüz OK denmedi, kesmek sözümüzü bozmaz.
//
// Bozuk yerden SONRA sağlam bir kayıt varsa sebep yarım kalan yazma olamaz, çünkü
// her zaman sona ekliyoruz. Dosyanın ortası bozulmuş demektir. Orada kesmek OK
// verilmiş kayıtları silerdi. Bu yüzden hiçbir şey silmeden hata dönüyoruz ve
// koordinatör açılmıyor. Kubra'nın disk.go'da izlediği kural da aynı.
func (y *ShardYerlesim) katalogYukle() error {
	// O_APPEND: her write, dosyanın o anki sonuna yapılır.
	yol := filepath.Join(y.veri, "katalog.log")
	f, err := os.OpenFile(yol, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if err := y.katalogOku(f, yol); err != nil {
		f.Close()
		return err
	}
	y.dosya = f
	log.Printf("katalog: %d kayıt %s dosyasından yüklendi", len(y.katalog), yol)
	return nil
}

// katalogOku, katalogYukle'nin asıl işidir. Ayrı olmasının nedeni, hata çıkarsa
// dosyanın tek bir yerde kapatılması.
func (y *ShardYerlesim) katalogOku(f *os.File, yol string) error {
	// Dosyanın adı, bulunduğu klasörde yazılıdır. Dosya yeni oluşturulduysa adının
	// da kalıcı olması için klasörü fsync ediyoruz.
	k, err := os.Open(y.veri)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.Sync(); err != nil {
		return err
	}

	// Kayıt başına 24 bayt: 1.000.000 kayıt 24 MB eder, tamamını okuyabiliriz.
	b, err := os.ReadFile(yol)
	if err != nil {
		return err
	}
	ofset := 0
	for ofset < len(b) {
		id, dugumler, boy, saglam := katalogCoz(b[ofset:])
		if !saglam {
			break
		}
		if _, var_ := y.katalog[id]; var_ {
			return fmt.Errorf("%s: id %d iki kez var (hiçbir şey silinmedi)", yol, id)
		}
		y.katalog[id] = dugumler
		ofset += boy
	}

	if ofset < len(b) {
		// Bozuk yerden sonra sağlam kayıt var mı? Sonraki kaydın nerede başladığını
		// bilemediğimiz için her baytı deniyoruz.
		for i := ofset + 1; i < len(b); i++ {
			if _, _, _, saglam := katalogCoz(b[i:]); saglam {
				return fmt.Errorf("%s: %d. bayttaki kayıt bozuk ama arkasında sağlam kayıt var, "+
					"dosyanın ortası bozulmuş (hiçbir şey silinmedi)", yol, ofset)
			}
		}
		log.Printf("katalog: sondaki yarım kayıt kesiliyor (%d → %d bayt)", len(b), ofset)
		if err := f.Truncate(int64(ofset)); err != nil {
			return err
		}
	}
	y.son = int64(ofset)

	// Koordinatör write ile fsync arasında öldüyse son kaydı okuyabiliriz ama kayıt
	// henüz diske inmemiş olabilir. Artık onu "var" sayacağımız için fsync ediyoruz.
	// Yukarıdaki kesme de bununla kalıcı oluyor.
	return y.esitle(f)
}

// katalogAyir, Ekle'nin başında çağrılır. id kayıtlıysa ya da başka bir ADD onu
// şu anda ekliyorsa ErrVar döner. Değilse id'yi bu ADD'ye ayırır.
//
// Bakma ve ayırma TEK Lock içinde olmalı. Önce bakıp kilidi bırakıp sonra
// ayırsaydık iki goroutine de "yok" görüp birlikte geçebilirdi.
//
// İkinci ADD birincinin sonucunu beklemiyor, hemen ErrVar alıyor. Birincisi
// başarısız olursa id boşa çıkar, istemci yeniden deneyebilir.
func (y *ShardYerlesim) katalogAyir(id uint64) error {
	y.mu.Lock()
	defer y.mu.Unlock()
	if _, var_ := y.katalog[id]; var_ || y.suren[id] {
		return ErrVar
	}
	y.suren[id] = true
	return nil
}

// katalogBirak, Ekle biterken çağrılır (defer). ADD başarılıysa id zaten
// katalogdadır. Başarısızsa id serbest kalır ve yeniden eklenebilir.
func (y *ShardYerlesim) katalogBirak(id uint64) {
	y.mu.Lock()
	defer y.mu.Unlock()
	delete(y.suren, id)
}

// katalogEkle, R düğüm onay verdikten sonra çağrılır. nil dönerse istemci OK alır.
//
// Sıra: write → fsync → bellek. write veriyi yalnızca işletim sisteminin belleğine
// koyar, fsync diske inene kadar bekler. Belleğe en son ekliyoruz ki GET ve ASK,
// diske inmemiş bir kaydı göstermesin.
//
// Koordinatör fsync'ten önce ölürse düğümlerde kopyalar kalır ama katalogda kayıt
// olmaz. İstemci OK almamıştır, kopyalar da hiçbir cevapta görünmez.
func (y *ShardYerlesim) katalogEkle(id uint64, dugumler []uint32) error {
	y.yazma.Lock()
	defer y.yazma.Unlock()
	if y.bozuk != nil {
		return y.bozuk
	}

	kayit := katalogKodla(id, dugumler)
	if _, err := y.dosya.Write(kayit); err != nil {
		// Örneğin disk doldu ve kaydın yarısı yazıldı. Yarım kısmı silmezsek
		// sonraki kayıt onun ardına eklenir ve dosyanın ortası bozuk kalır.
		if kesme := y.dosya.Truncate(y.son); kesme != nil {
			y.bozuk = fmt.Errorf("katalog.log'daki yarım kayıt silinemedi, yeni kayıt alınmıyor: %w", kesme)
		}
		return fmt.Errorf("katalog.log yazılamadı: %w", err)
	}
	if err := y.esitle(y.dosya); err != nil {
		// fsync hata verirse verinin ne kadarının diske indiği bilinemez. İkinci
		// fsync yanlışlıkla başarılı dönebilir. Bu yüzden yeniden denemiyoruz,
		// koordinatör yeniden açılana kadar yeni kayıt almıyoruz.
		y.bozuk = fmt.Errorf("katalog.log fsync edilemedi, yeni kayıt alınmıyor: %w", err)
		return y.bozuk
	}
	y.son += int64(len(kayit))

	y.mu.Lock() // yalnızca haritaya eklerken, fsync bittikten sonra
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
