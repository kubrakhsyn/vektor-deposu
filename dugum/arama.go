package dugum

// ═══════════════════════════════════════════════════════════════════════════
// mmap İLE ARAMA (ödev metni 5.4; puan bölümü A3). Yazan: Çiğdem
//
// ─── BU DOSYANIN GÖREVİ ────────────────────────────────────────────────────
//
// Bir soru vektörüne anlamca en yakın k kaydı bulmak. Bunun için vektor.dat'taki
// BÜTÜN vektörlerle iç çarpım yapılır (brute-force). Dosya read ile okunmaz, mmap
// ile belleğe eşlenir.
//
// ─── NEDEN AYRI DOSYA? ─────────────────────────────────────────────────────
//
// Diske yazma ve kurtarma (Kubra) disk.go'dadır. Arama burada durduğu için iki
// kişinin kodu birbirine karışmaz. disk.go'da eşlemeyle ilgili yalnızca birkaç satır
// vardır: esleme alanı ile esle ve eslemeyiKapat çağrıları.
//
// ─── NEDEN mmap? ───────────────────────────────────────────────────────────
//
// read, veriyi çekirdeğin sayfa önbelleğinden (page cache) bizim belleğimize
// KOPYALAR. 1.000.000 kayıt için bu, her aramada 1,5 GB kopya demektir. mmap ise
// önbellekteki sayfaları doğrudan sürecin adres alanına bağlar: kopya yoktur,
// dosya bir []byte dilimi gibi okunur. Bir sayfaya ilk dokunuşta page fault olur:
//
//	minor fault   sayfa zaten önbellekte, çekirdek yalnızca sayfa tablosuna yazar
//	major fault   sayfa önbellekte yok, çekirdek önce diskten okur (yavaş)
//
// ─── DOSYA BÜYÜYÜNCE NE OLUYOR? ────────────────────────────────────────────
//
// Kaydet, dosyanın sonuna sürekli kayıt ekler. Eşleme tam dosya boyunda olsaydı
// her yeni kayıttan sonra yeniden mmap gerekirdi. Bunun yerine eşleme dosyadan
// BÜYÜK açılır:
//
//	vektor.dat   [kayıtlar.........]
//	eşleme       [kayıtlar.........|........ boş pay ........]
//	                               ▲ buradan sonrasına HİÇ dokunulmaz
//
//   - Dosya büyüyünce yeni kayıtlar kendiliğinden payın içinde görünür (Linux'ta
//     MAP_SHARED eşleme ile write aynı sayfa önbelleğini kullanır).
//   - Pay yalnızca adres aralığıdır, RAM ya da disk harcamaz.
//   - Dosyanın bittiği sayfadan ötesine dokunmak süreci SIGBUS ile öldürür. Bu
//     yüzden sınır, eşlemenin boyu değil, her zaman d.kayit'tır.
//   - Pay bitince İKİ KATI büyüklükte yeni bir eşleme açılır. Boy her seferinde
//     ikiye katlandığı için 1.000.000 kayda ulaşana kadar yalnızca ~10 kez olur.
//
// ─── ARAMA SÜRERKEN KAYIT EKLENEBİLİYOR MU? ────────────────────────────────
//
// Evet. Uzun süren kısım (tarama) hiçbir kilit tutmaz. Kilit yalnızca başta
// "kaç kayıt var, eşleme hangisi?" sorusu ve sonda metinleri okumak için, kısa
// süre alınır. Bu şu iki nedenle güvenlidir:
//
//  1. Dosya yalnızca sona eklenir. İlk n kayıt bir daha değişmez; arama da
//     yalnızca başladığı andaki n kayda bakar. Sonradan gelenler o aramada
//     görünmez, bir sonrakinde görünür.
//  2. Tarama sürerken eşleme yenilenirse eskisi hemen bırakılmaz (munmap);
//     onu kullanan aramaların bitmesi beklenir. Beklenmeseydi arama, artık
//     sürece ait olmayan bir adresi okur ve düğüm SIGSEGV ile ölürdü.
//
// ─── KULLANILAN SİSTEM ÇAĞRILARI ───────────────────────────────────────────
//
//	Go              çekirdek   ne için
//	unix.Mmap       mmap       vektor.dat'ı belleğe eşlemek
//	unix.Munmap     munmap     eşlemeyi bırakmak
//	(File).ReadAt   pread64    bulunan k kaydın metnini okumak (metinOku, disk.go)

import (
	"encoding/binary" // LittleEndian
	"fmt"             // Errorf
	"log"             // Printf
	"math"            // Inf
	"sync"            // WaitGroup
	"unsafe"          // Pointer, Slice

	"golang.org/x/sys/unix" // Mmap, Munmap, PROT_READ, MAP_SHARED

	"vektordeposu/vektor" // Boyut, EnIyiK, Sonuc
)

// EnAzEsleme, eşlemenin en az kaç kayıtlık açılacağıdır (~1,5 MB). Boş dosyada
// da işe yarar: uzunluğu 0 olan mmap EINVAL döner, en az değer bunu önler.
const EnAzEsleme = 1024

// adayTamponu, taramada en fazla kaç adayın biriktirileceğidir (bkz. tara).
const adayTamponu = 4096

// ═══ 1. EŞLEME ══════════════════════════════════════════════════════════════

// esleme, vektor.dat'ın belleğe eşlenmiş hâlidir.
type esleme struct {
	b []byte // eşlenen bölge; sonundaki pay dosyanın dışında olabilir

	// Bu eşleme üzerinde şu an süren aramaların sayacı. munmap'ten önce sıfıra
	// inmesi beklenir (birak).
	aramalar sync.WaitGroup
}

// kapasite, eşlemenin kaç kaydı kapsayabildiğidir.
func (e *esleme) kapasite() int { return len(e.b) / VektorKayitBoyu }

// birak, süren aramalar bitince eşlemeyi kaldırmaktadır.
func (e *esleme) birak() {
	e.aramalar.Wait()
	if err := unix.Munmap(e.b); err != nil {
		log.Printf("UYARI: munmap: %v", err)
	}
}

// esle, d.kayit kaydın tamamını ve büyüme payını kapsayan bir eşleme açmakta,
// varsa eskisini bırakmaktadır. Var olan eşleme yetiyorsa hiçbir şey yapmaz.
//
// Çağıranlar: AcDiskDepo (açılışta) ve eslemeyiAl (pay bitince). d.mu, Lock ile
// tutuluyor olmalıdır; açılışta depoyu henüz kimse kullanmadığı için gerekmez.
func (d *DiskDepo) esle() error {
	if d.esleme != nil && d.esleme.kapasite() >= d.kayit {
		return nil
	}
	kapasite := max(EnAzEsleme, 2*d.kayit)

	// PROT_READ    yalnızca okunacak; yazma işi Kaydet'in write çağrısındadır.
	//              Yanlışlıkla yazılırsa dosya bozulmaz, süreç SIGSEGV alır.
	// MAP_SHARED   eşleme, sayfa önbelleğinin kendisidir: Kaydet'in write ile
	//              eklediği kayıt burada görünür. MAP_PRIVATE'ta bunun garantisi yoktur.
	b, err := unix.Mmap(int(d.vektorDosya.Fd()), 0, kapasite*VektorKayitBoyu, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		return fmt.Errorf("vektor.dat eşlenemedi: %w", err)
	}
	if eski := d.esleme; eski != nil {
		// Eskisini kullanan arama olabilir. Beklemek arka planda yapılır; yoksa
		// d.mu tutulurken beklenir, Kaydet ve Getir de dururdu.
		go eski.birak()
	}
	d.esleme = &esleme{b: b}
	return nil
}

// eslemeyiKapat, Kapat'ın çağırdığı son temizliktir. d.mu, Lock ile tutuluyor
// olmalıdır. Süren tarama varsa bitmesi beklenir; tarama d.mu'yu istemediği için
// kilitlenme olmaz.
func (d *DiskDepo) eslemeyiKapat() {
	if d.esleme != nil {
		d.esleme.birak()
		d.esleme = nil
	}
}

// eslemeyiAl, bir aramanın kullanacağı eşlemeyi ve kayıt sayısını birlikte
// vermektedir. Dönen eşlemenin sayacı artırılmıştır: çağıran, işi bitince
// aramalar.Done() çağırmalıdır.
//
// Eşlemenin büyütülmesi Kaydet'te değil burada, ihtiyaç olunca yapılır. Kaydet'te
// yapılsaydı ve mmap hata verseydi, diske yazılmış sağlam bir kayıt için hata
// dönmek gerekirdi. Burada mmap hatası yalnızca o aramayı etkiler.
func (d *DiskDepo) eslemeyiAl() (*esleme, int, error) {
	// Hızlı yol: eşleme yetiyor. RLock olduğu için aramalar birbirini beklemez.
	d.mu.RLock()
	if e := d.esleme; e != nil && e.kapasite() >= d.kayit {
		defer d.mu.RUnlock()
		e.aramalar.Add(1)
		return e, d.kayit, nil
	}
	d.mu.RUnlock()

	// Yavaş yol: pay bitmiş ya da depo kapanmış. RLock, Lock'a yükseltilemez; bu
	// yüzden bırakılıp yeniden alınır. Arada başka bir arama eşlemeyi büyütmüş
	// olabilir, esle bunu kendisi denetler.
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.vektorDosya == nil {
		return nil, 0, errKapali
	}
	if err := d.esle(); err != nil {
		return nil, 0, err
	}
	d.esleme.aramalar.Add(1)
	return d.esleme, d.kayit, nil
}

// ═══ 2. ARAMA ═══════════════════════════════════════════════════════════════

// Ara, sorgu vektörüne en yakın k kaydı skor sırasıyla döndürmektedir (Depo
// arayüzü, depo.go). Çağıran: sunucu.go (gRPC Ara). Kaydet, Getir ve başka
// Ara'larla aynı anda çalışabilir.
func (d *DiskDepo) Ara(sorgu []float32, k int) ([]vektor.Sonuc, error) {
	if len(sorgu) != vektor.Boyut {
		return nil, vektor.ErrBoyut
	}
	if k <= 0 {
		return nil, nil
	}

	// 1. Eşlemeyi ve o anki kayıt sayısını al (kısa kilit).
	e, n, err := d.eslemeyiAl()
	if err != nil {
		return nil, err
	}

	// 2. Bütün vektörleri tara (kilit yok; uzun süren kısım budur).
	sonuclar := tara(e.b[:n*VektorKayitBoyu], sorgu, k)
	e.aramalar.Done() // eşlemeyle işimiz bitti, artık munmap edilebilir

	// 3. Yalnızca kazanan k kaydın metnini metin.dat'tan oku (kısa kilit). Metinler
	// tarama sırasında okunsaydı 1.000.000 gereksiz pread yapılırdı.
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.metinDosya == nil {
		return nil, errKapali // tarama sürerken depo kapatıldı
	}
	for i := range sonuclar {
		// vektor.dat'taki her id haritada vardır: Kaydet önce metni yazar,
		// kurtar da açılışta iki dosyanın id'lerini karşılaştırır (disk.go).
		if sonuclar[i].Metin, err = d.metinOku(d.ofset[sonuclar[i].ID]); err != nil {
			return nil, err
		}
	}
	return sonuclar, nil
}

// tara, art arda dizilmiş vektor.dat kayıtlarını dolaşıp en iyi k tanesini
// (metinsiz) döndürmektedir. Verinin mmap'ten mi read'den mi geldiğini bilmez;
// M1 ölçümünde iki yöntem de bu fonksiyonu kullanır, böylece aradaki fark
// yalnızca okuma yönteminden kaynaklanır.
//
// EN İYİ k NASIL SEÇİLİYOR? 1.000.000 skorun hepsini biriktirip sıralamak hem
// yavaş olur hem her aramada ~40 MB bellek harcardı. Bunun yerine adaylar küçük
// bir tamponda toplanır. Tampon dolunca vektor.EnIyiK ile k taneye indirilir ve
// k. sıradakinin skoru "eşik" olur. Eşikten düşük skorlu kayıt artık ilk k'ye
// giremeyeceği için tampona hiç alınmaz.
func tara(kayitlar []byte, sorgu []float32, k int) []vektor.Sonuc {
	tampon := max(adayTamponu, 2*k)
	adaylar := make([]vektor.Sonuc, 0, min(tampon, len(kayitlar)/VektorKayitBoyu))
	esik := float32(math.Inf(-1)) // başta herkes aday

	for ; len(kayitlar) >= VektorKayitBoyu; kayitlar = kayitlar[VektorKayitBoyu:] {
		skor := icCarpim(sorgu, vektorGorunumu(kayitlar))
		// "<" yerine "<=" yazılsaydı eşit skorlu kayıtlar atılırdı. Oysa eşit
		// skorda küçük id kazanmalıdır (EnIyiK) ve o id daha sonra gelebilir.
		if skor < esik {
			continue
		}
		adaylar = append(adaylar, vektor.Sonuc{ID: binary.LittleEndian.Uint64(kayitlar), Skor: skor})
		if len(adaylar) == tampon {
			adaylar = vektor.EnIyiK(adaylar, k)
			esik = adaylar[k-1].Skor
		}
	}
	return vektor.EnIyiK(adaylar, k)
}

// icCarpim, iki vektörün iç çarpımını her işlemcide AYNI baytlarla hesaplamaktadır.
//
// NEDEN vektor.IcCarpim KULLANILMIYOR? 4 bilgisayarla yapılan T2 denemesinde bir
// düğüm ölünce 20 sorunun 2'sinde sonuç değişti. Kayıt kaybı yoktu. Fark şuradan
// geliyordu: oradaki t += a[i] * b[i] satırını Go, arm64'te (Apple M) tek bir FMA
// komutuna çevirir. FMA çarpıp toplar ve bir kez yuvarlar. amd64'te (Intel, AMD)
// ise önce çarpım, sonra toplam yuvarlanır. Aynı kaydın iki kopyası biri Mac'te
// biri Windows'ta durduğunda skorları son basamaklarda farklı çıkabiliyordu. Düğüm
// ölüp cevap öbür kopyadan gelince, skoru neredeyse eşit kayıtlar yer değiştiriyordu.
//
// float32(...) çevrimi çarpımın sonucunu hemen yuvarlatır. Go dil tanımına göre
// açık çevrim, iki işlemin birleştirilmesini engeller. Çevrim gereksiz görünse de
// SİLİNMEMELİDİR (denetleyen test: TestIcCarpimHerIslemcideAyni).
func icCarpim(a, b []float32) float32 {
	var t float32
	for i := range a {
		t += float32(a[i] * b[i])
	}
	return t
}

// vektorGorunumu, bir kaydın 1536 baytlık vektör kısmını KOPYALAMADAN []float32
// olarak göstermektedir. vektor.Coz kullanılsaydı her kayıt için yeni bir dilim
// ayrılır ve 384 sayı tek tek çevrilirdi; mmap'in kazandırdığı kopyasızlık
// boşa giderdi.
//
// unsafe burada iki koşulla güvenlidir:
//
//   - Hizalama: float32'nin adresi 4'ün katı olmalıdır. Eşleme sayfa başında
//     başlar, kayıt boyu (1544) ve id'nin boyu (8) da 4'ün katıdır.
//   - Bayt sırası: dosya little-endian'dır; amd64 ve arm64 işlemciler de öyledir.
func vektorGorunumu(kayit []byte) []float32 {
	b := kayit[8:VektorKayitBoyu] // baştaki 8 bayt id'dir; sınır denetimi de burada yapılır
	return unsafe.Slice((*float32)(unsafe.Pointer(&b[0])), vektor.Boyut)
}
