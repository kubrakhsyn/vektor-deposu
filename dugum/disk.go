package dugum

// ★★★ BU DOSYA SİZİN YAZACAĞINIZ KISIMDIR (Görev A: sistem çağrılarıyla diske yazma) ★★★
//
// DiskDepo, Depo arayüzünü (depo.go) diske yazarak gerçekleştirmektedir. Düğüm
// "-depo disk" parametresiyle (docker-compose.yml'de DEPO=disk) bu depoyu kullanmaktadır.
// Bütün ayrıntılar ödev dokümanının "Görev A" bölümündedir. Özet:
//
// DOSYALAR (veri klasöründe, ikisi de yalnızca sona ekleme ile yazılmaktadır):
//
//	metin.dat   [id: uint64][uzunluk: uint32][crc32: uint32][metin: uzunluk bayt]
//	vektor.dat  [id: uint64][384 × float32]            (sabit 1544 bayt)
//
//	Bütün sayılar little-endian'dır. crc32, metin baytlarının IEEE CRC32 değeridir.
//
// KAYDET (yazma sırası değiştirilmemelidir):
//
//  1. metin.dat sonuna ekleyiniz → fsync
//  2. vektor.dat sonuna ekleyiniz → fsync
//  3. Ancak bundan sonra nil döndürünüz.
//
//	Aynı id ikinci kez gelirse diske yazmadan nil döndürünüz.
//
// AÇILIŞ (kill -9 sonrası kurtarma):
//
//  1. metin.dat'ı baştan okuyunuz, her kaydın CRC'sini doğrulayınız ve bellekte
//     id → dosya ofseti haritasını kurunuz. Sondaki yarım ya da bozuk kaydı
//     ftruncate ile kesiniz.
//  2. vektor.dat boyutu 1544'ün katı değilse sondaki yarım kaydı kesiniz.
//     (metin.dat'ta olmayan id'lerin vektörleri ne olacak? Kurgulayınız.)
//  3. vektor.dat'ı mmap ile belleğe eşleyiniz.
//
// ARA:
//
//	mmap edilmiş vektor.dat üzerinde brute-force iç çarpım yapınız (vektor.IcCarpim,
//	vektor.EnIyiK hazırdır). Dosya büyüdükçe eşlemenin nasıl genişletileceğini
//	kurgulayınız ve README'de açıklayınız. Ara sürerken Kaydet gelebilmektedir.
//
// Kullanılabilecek paketler: os, syscall, golang.org/x/sys/unix, encoding/binary,
// hash/crc32, sync. Hazır veritabanı kütüphanesi kullanılamaz.

// ═══════════════════════════════════════════════════════════════════════════
// Yukarıdaki açıklama hocanın şablonundandır. Buradan sonrası bizim yazdığımız kısımdır.
//
// ─── KİM NEYİ YAZDI? (ödev metni, Tablo 11) ──────────────────────────────
//
//	Kubra   dosyaları açma, kurtarma, Kaydet, Getir   (5.1-5.3; A1, A2)   bu dosya
//	Çiğdem  mmap ile Ara, eşlemenin büyütülmesi       (5.4; A3)           arama.go
//
// ─── BU DOSYANIN GÖREVİ ────────────────────────────────────────────────────
//
// Bir depolama düğümüne gelen kaydı (id + metin + vektör) diske KALICI olarak
// yazmak, id ile geri okumak ve düğüm kill -9 ile öldürülüp yeniden açıldığında
// dosyaları tutarlı hâle getirmek.
//
// ─── NE EKSİKTİ, BİZ NEYİ YAZDIK? ──────────────────────────────────────────
//
// Şablondaki hazır BellekDepo (bellek.go) kayıtları yalnızca RAM'de tutuyordu:
// süreç ölünce her şey kayboluyordu. DiskDepo'nun fonksiyonları ise boştu ve
// "henüz yazılmadı" hatası döndürüyordu.
//
//	Şablonda boştu, doldurduk:
//	  DiskDepo        alanlar: açık dosyalar, id → ofset haritası, kilitler
//	  AcDiskDepo      dosyaları açar, kurtarmayı çalıştırır
//	  Kaydet          metin → fsync → vektör → fsync → onay
//	  Getir           id'den metne ulaşır (pread)
//	  Sayi, Kapat     kayıt sayısı; dosyaları kapatma
//	Yardımcı olarak ekledik:
//	  dosyalariAc     metin.dat ve vektor.dat'ı açar, yoksa oluşturur
//	  kurtar          açılışta dosyaları tarar, yarım kalan kaydı keser, kalanı fsync eder
//	  metinleriTara   kurtar'ın 1. adımı: metin.dat'ı CRC ile doğrular
//	  idleriDogrula   kurtar'ın son denetimi: iki dosyadaki id'leri karşılaştırır
//	  vektorIDsi      vektor.dat'taki bir kaydın yalnızca id'sini okur
//	  ekle, geriAl    sona yazıp fsync etme; yarıda kalan yazmayı silme
//	  metinOku        verilen ofsetteki metni okur
//
// ─── DİĞER DOSYALARLA BAĞLANTISI ───────────────────────────────────────────
//
//	koordinator/yerlesim.go (Görev B)
//	        │ gRPC Kaydet / Getir / Ara
//	        ▼
//	dugum/sunucu.go     hazır; gelen isteği Depo arayüzüne iletir
//	        │
//	        ▼
//	dugum/depo.go       hazır; Depo arayüzü (sözleşme)
//	        │
//	        ▼
//	dugum/disk.go       BU DOSYA; arayüzü diske yazarak gerçekleştirir
//	        │
//	        ▼
//	metin.dat, vektor.dat
//
//   - cmd/dugum/main.go: "-depo disk" verilince AcDiskDepo'yu, düzgün kapanışta
//     Kapat'ı çağırır.
//   - dugum/uyelik.go: Sayi() değerini kalp atışında koordinatöre bildirir
//     (STATS çıktısındaki sayı).
//   - vektor/vektor.go: vektörün bayt uzunluğu (vektor.Bayt = 1536) oradan gelir.
//   - dugum/disk_test.go: bu dosyanın testleri ve M2 ölçümü.
//
// ─── KULLANILAN SİSTEM ÇAĞRILARI ───────────────────────────────────────────
//
//	Go                    çekirdek      ne için
//	os.OpenFile           openat        dosyayı açmak / oluşturmak
//	(*os.File).Write      write         dosyanın sonuna eklemek
//	(*os.File).Sync       fsync         sayfa önbelleğindeki veriyi diske indirmek
//	(*os.File).ReadAt     pread64       belirli bir ofsetten okumak
//	(*os.File).Truncate   ftruncate     yarım kalan sonu kesmek
//	(*os.File).Stat       fstat         dosya boyutunu öğrenmek

import (
	"bufio"           // NewReaderSize
	"encoding/binary" // LittleEndian
	"errors"          // New, Is, Join
	"fmt"             // Errorf
	"hash/crc32"      // ChecksumIEEE
	"io"              // ReadFull, EOF, ErrUnexpectedEOF, NewSectionReader
	"log"             // Printf
	"os"              // OpenFile, Open
	"path/filepath"   // Join
	"sync"            // Mutex, RWMutex

	"vektordeposu/vektor" // Bayt, ErrBoyut, Sonuc
)

// Dosya biçiminin sabit boyları (ödev metni 5.1).
const (
	MetinBaslikBoyu = 8 + 4 + 4       // id + uzunluk + crc32
	VektorKayitBoyu = 8 + vektor.Bayt // id + 384 × float32 = 1544
)

// AzamiMetin, bir metnin en fazla kaç bayt olabileceğidir (ödev metni, bölüm 4).
// Koordinatör bunu zaten denetlemektedir (koordinator/protokol.go, MaksMetin).
// Burada yeniden denetlenmesinin nedeni kurtarmadır: bozuk bir başlıkta uzunluk
// alanı 4 milyar okunabilir; sınır olmasa o kadar bellek ayrılmaya çalışılırdı.
const AzamiMetin = 4096

var (
	errKapali = errors.New("depo kapalı")
	errMetin  = errors.New("metin 1-4096 bayt olmalıdır")
)

// ═══ 0. TİP, AÇILIŞ VE KAPANIŞ ══════════════════════════════════════════════

type DiskDepo struct {
	klasor string

	// İKİ KİLİT VARDIR. İkisi birden alınacaksa sıra hep yazma → mu'dur; ters
	// sırada alan iki goroutine birbirini sonsuza kadar bekleyebilir.
	//
	//	yazma  Aynı anda tek bir Kaydet dosyalara yazsın diye. write ve fsync
	//	       boyunca (milisaniyeler) tutulur. Getir bu kilidi ALMAZ.
	//	mu     ofset ve kayit alanlarını korur. Kaydet bunu yalnızca en sonda,
	//	       kaydı görünür yaparken çok kısa süre Lock ile tutar. Getir RLock alır.
	//
	// Tek kilit olsaydı, her fsync sürerken bütün okumalar da beklerdi.
	yazma sync.Mutex
	mu    sync.RWMutex

	metinDosya  *os.File         // metin.dat
	vektorDosya *os.File         // vektor.dat
	ofset       map[uint64]int64 // id → kaydın metin.dat içindeki başlangıcı
	kayit       int              // iki dosyada da eksiksiz bulunan kayıt sayısı

	// Aşağıdakileri yazma kilidi korur.
	metinSon  int64                // metin.dat'ta son sağlam kaydın bittiği bayt
	vektorSon int64                // vektor.dat'ta son sağlam kaydın bittiği bayt
	bozuk     error                // nil değilse depo artık kayıt kabul etmemektedir
	esitle    func(*os.File) error // fsync; yalnızca testler ve M2 ölçümü değiştirir

	esleme *esleme // vektor.dat'ın mmap edilmiş hâli (arama.go); mu korur
}

// AcDiskDepo, klasördeki dosyaları açmakta (yoksa oluşturmakta), kurtarma
// adımlarını uygulamakta ve depoyu kullanıma hazırlamaktadır.
// Çağıran: cmd/dugum/main.go
func AcDiskDepo(klasor string) (*DiskDepo, error) {
	d := &DiskDepo{klasor: klasor, ofset: map[uint64]int64{}, esitle: (*os.File).Sync}
	if err := d.dosyalariAc(); err != nil {
		d.Kapat()
		return nil, err
	}
	if err := d.kurtar(); err != nil {
		d.Kapat()
		return nil, err
	}
	// vektor.dat burada mmap ile eşlenir (arama.go). kurtar'dan SONRA
	// olmalıdır: dosyanın boyu artık tam olarak d.kayit × VektorKayitBoyu'dur.
	if err := d.esle(); err != nil {
		d.Kapat()
		return nil, err
	}
	return d, nil
}

// Sayi, depodaki kayıt sayısıdır. Çağıran: uyelik.go (kalp atışı) ve main.go.
func (d *DiskDepo) Sayi() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.kayit
}

// Kapat, dosyaları kapatmaktadır (close). Yarım açılmış bir depo için de
// çağrılabilir. kill -9'da bu fonksiyon ÇALIŞMAZ; o yüzden kalıcılık hiçbir
// zaman Kapat'a bırakılmaz, her Kaydet kendi fsync'ini yapar.
func (d *DiskDepo) Kapat() error {
	d.yazma.Lock() // sürmekte olan Kaydet bitsin
	defer d.yazma.Unlock()
	d.mu.Lock() // sürmekte olan Getir bitsin
	defer d.mu.Unlock()
	d.eslemeyiKapat() // munmap (arama.go)
	var hata error
	for _, f := range []*os.File{d.metinDosya, d.vektorDosya} {
		if f != nil {
			hata = errors.Join(hata, f.Close())
		}
	}
	d.metinDosya, d.vektorDosya = nil, nil
	return hata
}

// ═══ 1. DOSYALARI AÇMA ══════════════════════════════════════════════════════

// dosyalariAc, d.metinDosya ve d.vektorDosya alanlarını doldurmaktadır.
// AcDiskDepo'nun ilk adımıdır.
func (d *DiskDepo) dosyalariAc() error {
	// O_RDWR    hem yazılacak (Kaydet) hem okunacak (Getir, kurtar)
	// O_CREATE  düğüm ilk kez açılıyorsa dosyalar oluşturulur
	// O_APPEND  her write, çekirdek tarafından dosyanın O ANKİ sonuna yapılır.
	//           Ödevdeki "yalnızca sona ekleme" kuralını çekirdeğe yaptırmış
	//           oluyoruz; ftruncate'ten sonra da ofset ayarlamak gerekmiyor.
	const bayrak = os.O_RDWR | os.O_CREATE | os.O_APPEND

	var err error
	if d.metinDosya, err = os.OpenFile(filepath.Join(d.klasor, "metin.dat"), bayrak, 0o644); err != nil {
		return err
	}
	if d.vektorDosya, err = os.OpenFile(filepath.Join(d.klasor, "vektor.dat"), bayrak, 0o644); err != nil {
		return err // açılmış olan metin.dat'ı AcDiskDepo, Kapat ile kapatır
	}

	// Bir dosyanın ADI kendi içinde değil, bulunduğu klasörde yazılıdır. Yeni
	// oluşturulan dosyayı fsync etmek içeriğini kalıcı yapar, adını yapmaz:
	// elektrik kesilirse dosya klasörde görünmeyebilir. Bu yüzden klasörün
	// kendisi de fsync edilmektedir.
	k, err := os.Open(d.klasor)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.Sync()
}

// ═══ 2. ÇÖKME SONRASI KURTARMA ══════════════════════════════════════════════

// kurtar, AcDiskDepo'nun ikinci adımıdır. İki dosyayı tutarlı hâle getirmekte,
// d.ofset ve d.kayit alanlarını doldurmaktadır.
//
// NEDEN GEREKLİ? Süreç, Kaydet'in herhangi bir satırında ölebilir. O anda diskte
// kalabilecekler (n = daha önce onaylanmış kayıt sayısı):
//
//	öldüğü an                          metin.dat        vektor.dat
//	metin yazılırken                   n + yarım kayıt  n
//	metin yazıldı, vektör yazılmadı    n + 1            n
//	vektör yazılırken                  n + 1            n + yarım kayıt
//	vektör yazıldı, onay gönderilmedi  n + 1            n + 1
//
// İlk üç durumda son kayda onay (OK) VERİLMEMİŞTİR, silinmesi sözü bozmaz.
// Dördüncüde kayıt tamdır ve kalır; koordinatör aynı id'yi yeniden gönderirse
// Kaydet yazmadan başarılı döner (idempotent).
//
// Süreç değil de BÜTÜN BİLGİSAYAR kapanırsa (elektrik kesintisi) bir durum daha
// vardır: vektör write ile yazılmış, fsync bitmemiştir. vektor.dat uzamış ama son
// kaydın baytları diske inmediği için sıfır kalmış olabilir. kill -9'da bu olmaz,
// çünkü çekirdek ayaktadır ve baytlar sayfa önbelleğinde durur.
//
// UZLAŞTIRMA KURALI: her iki dosyada da eksiksiz bulunan kayıtlar kalır, fazlası
// kesilir. Kaydet'ler sırayla yapıldığı için iki dosyanın i. kaydı aynı id'ye aittir.
//
// GÜVENLİK KURALI: tablodan görüldüğü gibi bir çökme, iki dosya arasında en fazla
// BİR kayıtlık fark bırakabilir. Fark daha büyükse sebep çökme değildir (ör.
// diskin ortasında bozulma). Bu durumda kesmek, OK verilmiş kayıtları silmek
// olurdu; hiçbir şey silinmeden hata dönülmekte ve düğüm açılmamaktadır.
func (d *DiskDepo) kurtar() error {
	metinBoy, err := boyut(d.metinDosya)
	if err != nil {
		return err
	}
	vektorBoy, err := boyut(d.vektorDosya)
	if err != nil {
		return err
	}

	// 1. adım: metin.dat'taki sağlam kayıtlar.
	kayitlar, err := metinleriTara(d.metinDosya, metinBoy)
	if err != nil {
		return err
	}

	// 2. adım: vektor.dat'taki tam kayıtlar. Kayıtlar sabit boyda (1544 bayt)
	// olduğu için taramak gerekmez; tam sayı bölmesi sondaki yarım kaydı atar.
	vektorSayisi := int(vektorBoy / VektorKayitBoyu)

	// 3. adım: uzlaştırma.
	n := min(len(kayitlar), vektorSayisi)
	if fark := max(len(kayitlar), vektorSayisi) - n; fark > 1 {
		return fmt.Errorf("%s: metin.dat'ta %d sağlam kayıt, vektor.dat'ta %d kayıt var; "+
			"çökme en fazla 1 fark bırakır, dosyalar bozulmuş olabilir (hiçbir şey silinmedi)",
			d.klasor, len(kayitlar), vektorSayisi)
	}
	if vektorSayisi > n {
		// vektör, metin fsync edildikten SONRA yazılır; demek ki bu metin bir
		// zamanlar sağlamdı ve sonradan bozuldu. Ödev metni sondaki bozuk kaydın
		// kesilmesini istemektedir; koordinatör öteki kopyadan okuyacaktır.
		log.Printf("UYARI: metin.dat'ın son kaydı bozuk; %d numaralı sıradaki kayıt siliniyor", n+1)
	}
	// Elektrik kesintisi: iki dosyanın boyu tutuyor ama SON vektörün id'si tutmuyor.
	// Son vektör diske inmemiş demektir; fsync'i bitmediği için ona OK verilmemiştir,
	// iki dosyadan da kesilir. Daha önceki bir kayıtta id tutmuyorsa sebep bu olamaz:
	// Kaydet, bir vektörün fsync'i bitmeden sonrakine geçmez. O durumu aşağıdaki
	// idleriDogrula yakalar ve hiçbir şey silinmez.
	if n > 0 && len(kayitlar) == vektorSayisi {
		id, err := d.vektorIDsi(n - 1)
		if err != nil {
			return err
		}
		if id != kayitlar[n-1].id {
			log.Printf("UYARI: son vektörün id'si %d, metnininki %d; yarım kalmış sayılıp %d numaralı sıradaki kayıt siliniyor",
				id, kayitlar[n-1].id, n)
			n--
		}
	}
	if err := d.idleriDogrula(kayitlar[:n]); err != nil {
		return err // kesmeden ÖNCE: şüpheli dosyaya dokunulmaz
	}

	d.vektorSon = int64(n) * VektorKayitBoyu
	d.metinSon = 0
	if n > 0 {
		d.metinSon = kayitlar[n-1].son
	}
	if err := d.kes(d.metinDosya, metinBoy, d.metinSon); err != nil {
		return err
	}
	if err := d.kes(d.vektorDosya, vektorBoy, d.vektorSon); err != nil {
		return err
	}

	// 4. adım: kalan kayıtları fsync et.
	//
	// NEDEN GEREKLİ? Dosyadan okuyabildiğimiz bayt diskte değil, yalnızca sayfa
	// önbelleğinde (RAM) olabilir. fsync yapılmasaydı şu sıra veri kaybettirirdi:
	//   a. Kaydet vektörü write ile yazdı, fsync'ten ÖNCE kill -9 geldi. Çekirdek
	//      ölmediği için baytlar sayfa önbelleğinde durur.
	//   b. Düğüm yeniden açılır, son kayıt tam görünür ve kabul edilir.
	//   c. Koordinatör aynı id'yi yeniden gönderir. Kaydet, id haritada olduğu
	//      için yazmadan ve fsync etmeden nil döner.
	//   d. Hemen ardından elektrik kesilirse onaylanmış kayıt kaybolur.
	//
	// Bu yüzden haritaya giren her kayıt önce fsync edilir, yani Kaydet'in
	// "haritadaki her kayıt fsync edilmiştir" varsayımı açılıştan sonra da doğrudur.
	// Bedeli Kaydet başına değil, açılış başına iki fsync'tir. fsync kesmeden SONRA
	// yapıldığı için yeni dosya boyunu da kalıcı yapar.
	//
	// Yukarıdaki durum yalnızca vektor.dat'ta oluşabilir, çünkü vektör ancak metnin
	// fsync'i bitince yazılır. metin.dat'ı da fsync ediyoruz ki doğruluk bu sıraya bağlı kalmasın.
	// fsync hata verirse kayıtlara güvenilemez, düğüm açılmaz.
	for _, f := range []*os.File{d.metinDosya, d.vektorDosya} {
		if err := d.esitle(f); err != nil {
			return fmt.Errorf("kurtarma: %s fsync edilemedi: %w", f.Name(), err)
		}
	}

	// 5. adım: bellekteki id → ofset haritası. Diskte ayrıca saklanmaz, her
	// açılışta metin.dat'tan yeniden kurulur; böylece "harita ile dosya
	// uyuşmuyor" diye bir hata türü hiç oluşmaz.
	for _, k := range kayitlar[:n] {
		if _, var_ := d.ofset[k.id]; var_ {
			return fmt.Errorf("%s: id %d metin.dat'ta iki kez var", d.klasor, k.id)
		}
		d.ofset[k.id] = k.ofset
	}
	d.kayit = n
	return nil
}

// metinKaydi, metin.dat'taki sağlam bir kaydın yeridir.
type metinKaydi struct {
	id    uint64
	ofset int64 // kaydın (başlığının) ilk baytı
	son   int64 // kaydın bittiği yer = sonraki kaydın başlangıcı
}

// metinleriTara, metin.dat'ı baştan okuyup sağlam kayıtları döndürmektedir. İlk
// yarım ya da bozuk kayıtta durur: uzunluklar değişken olduğu için ondan sonraki
// kaydın nerede başladığına güvenilemez.
//
// Okuma hatası (ör. disk arızası, EIO) ile yarım kayıt ayrı şeylerdir. Hata
// "dosya burada bitti" sanılsaydı sağlam kayıtlar kesilirdi; bu yüzden hata
// çağırana döndürülmektedir.
func metinleriTara(f *os.File, boy int64) ([]metinKaydi, error) {
	// bufio, her kayıt için ayrı read yapmak yerine 1 MB'lık parçalar okur.
	r := bufio.NewReaderSize(io.NewSectionReader(f, 0, boy), 1<<20)
	var kayitlar []metinKaydi
	var ofset int64
	baslik := make([]byte, MetinBaslikBoyu)
	metin := make([]byte, AzamiMetin)
	for {
		// io.ReadFull: istenen baytların hepsi gelene kadar okur.
		if _, err := io.ReadFull(r, baslik); err != nil {
			if dosyaBitti(err) {
				return kayitlar, nil // tam bitti ya da başlık yarım
			}
			return nil, err
		}
		id := binary.LittleEndian.Uint64(baslik[0:])
		uzunluk := binary.LittleEndian.Uint32(baslik[8:])
		crc := binary.LittleEndian.Uint32(baslik[12:])

		// Uzunluk 0 da geçersizdir. Elektrik kesintisinden sonra dosyanın sonu
		// sıfırlarla dolu kalabilir; boş metnin CRC'si de 0 olduğundan 16 sıfır
		// bayt, bu denetim olmasa "id 0, boş metin" diye sağlam sayılırdı.
		if uzunluk == 0 || uzunluk > AzamiMetin {
			return kayitlar, nil
		}
		if _, err := io.ReadFull(r, metin[:uzunluk]); err != nil {
			if dosyaBitti(err) {
				return kayitlar, nil // metin yarım
			}
			return nil, err
		}
		// CRC32, metnin parmak izidir: tek bir bit bile değişse sonuç değişir.
		if crc32.ChecksumIEEE(metin[:uzunluk]) != crc {
			return kayitlar, nil // metin bozuk
		}
		son := ofset + MetinBaslikBoyu + int64(uzunluk)
		kayitlar = append(kayitlar, metinKaydi{id: id, ofset: ofset, son: son})
		ofset = son
	}
}

// dosyaBitti: EOF tam sınırda bitti, ErrUnexpectedEOF ortada bitti demektir.
func dosyaBitti(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// idleriDogrula, iki dosyanın i. kayıtlarının aynı id'ye ait olduğunu
// denetlemektedir. metin.dat'ın CRC'si id'yi KAPSAMAZ (biçim ödevde böyle
// verilmiştir); bozulan bir id ancak bu karşılaştırmayla yakalanabilir.
// Ara da (arama.go) vektor.dat'taki her id'nin d.ofset'te bulunduğuna güvenebilir.
func (d *DiskDepo) idleriDogrula(kayitlar []metinKaydi) error {
	for i, k := range kayitlar {
		id, err := d.vektorIDsi(i)
		if err != nil {
			return err
		}
		if id != k.id {
			return fmt.Errorf("%s: %d. kaydın id'si metin.dat'ta %d, vektor.dat'ta %d (hiçbir şey silinmedi)",
				d.klasor, i+1, k.id, id)
		}
	}
	return nil
}

// vektorIDsi, vektor.dat'taki i. kaydın (0'dan başlar) id'sini okumaktadır. pread
// ile yalnızca 8 bayt okunur; 1536 baytlık vektör atlanır.
func (d *DiskDepo) vektorIDsi(i int) (uint64, error) {
	var b [8]byte
	if _, err := d.vektorDosya.ReadAt(b[:], int64(i)*VektorKayitBoyu); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

// kes, dosyayı ftruncate ile yeniBoy'a indirmektedir. Zaten o boydaysa dokunmaz.
// Yeni boyu kalıcı yapan fsync burada değil, kurtar'ın 4. adımındadır.
func (d *DiskDepo) kes(f *os.File, eskiBoy, yeniBoy int64) error {
	if eskiBoy == yeniBoy {
		return nil
	}
	log.Printf("kurtarma: %s sonundan %d bayt kesiliyor (%d → %d)", f.Name(), eskiBoy-yeniBoy, eskiBoy, yeniBoy)
	return f.Truncate(yeniBoy)
}

func boyut(f *os.File) (int64, error) {
	b, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return b.Size(), nil
}

// ═══ 3. KAYDETME ════════════════════════════════════════════════════════════

// Kaydet, Depo arayüzünün (depo.go) en önemli sözünü tutmaktadır: nil döndüyse
// kayıt KALICIDIR. Çağıran: sunucu.go (gRPC). Her istek ayrı goroutine'dedir;
// yani bu fonksiyon aynı anda birçok kez çağrılabilir.
//
// SIRA NEDEN BÖYLE?
//
//   - write tek başına yetmez: veriyi yalnızca çekirdeğin sayfa önbelleğine (RAM)
//     koyar. fsync, disk "yazdım" diyene kadar bekler. fsync, write'tan ÖNCE
//     yapılsaydı yeni kaydı kapsamazdı.
//   - Önce metin, sonra vektör: Ara, kayıtları vektor.dat'ta bulup metnini
//     metin.dat'tan okur. Bu sırayla, diskteki her vektörün metni de kesin vardır.
//     Tersi olsaydı çökmeden sonra metni olmayan vektörler kalabilirdi.
func (d *DiskDepo) Kaydet(id uint64, metin string, v []byte) error {
	// Geçersiz girdi diske hiç ulaşmamalıdır; kurtarma onu "bozuk" sayardı.
	if len(v) != vektor.Bayt {
		return vektor.ErrBoyut
	}
	if len(metin) == 0 || len(metin) > AzamiMetin {
		return errMetin
	}

	// Dosyaya aynı anda tek Kaydet yazar. Aynı id iki goroutine'den gelirse
	// ikincisi burada bekler, sonra aşağıdaki denetimde kaydı bulur ve çıkar.
	d.yazma.Lock()
	defer d.yazma.Unlock()

	if d.metinDosya == nil {
		return errKapali
	}

	// Idempotent: id varsa diske yazmadan başarılı dönülür. Haritadaki her kayıt
	// fsync edilmiş olduğu için verilen söz burada da geçerlidir.
	d.mu.RLock()
	_, var_ := d.ofset[id]
	d.mu.RUnlock()
	if var_ {
		return nil
	}
	if d.bozuk != nil {
		return d.bozuk
	}

	// 1. metin.dat sonuna ekle → fsync
	if err := d.ekle(d.metinDosya, metinKaydiKodla(id, metin)); err != nil {
		return d.geriAl(err)
	}
	// 2. vektor.dat sonuna ekle → fsync
	if err := d.ekle(d.vektorDosya, vektorKaydiKodla(id, v)); err != nil {
		return d.geriAl(err)
	}

	// 3. Kayıt artık diskte. Şimdi Getir'e görünür yapılır. mu yalnızca burada,
	// fsync'ler bittikten sonra ve kısa süre tutulur.
	d.mu.Lock()
	// Eşleme burada değil, gerektiğinde Ara'da büyütülür (arama.go, eslemeyiAl).
	d.ofset[id] = d.metinSon // kayıt, eski sonun olduğu yerden başlar
	d.kayit++
	d.mu.Unlock()
	d.metinSon += int64(MetinBaslikBoyu + len(metin))
	d.vektorSon += VektorKayitBoyu
	return nil // 4. sunucu.go koordinatöre onay döner
}

// ekle, kaydı dosyanın sonuna yazıp fsync etmektedir. Write, çekirdek baytların
// bir kısmını yazarsa kalanı için write'ı kendisi yineler ya da hata döner.
func (d *DiskDepo) ekle(f *os.File, kayit []byte) error {
	if _, err := f.Write(kayit); err != nil {
		return err
	}
	if err := d.esitle(f); err != nil {
		// Başarısız bir fsync'ten sonra hangi sayfaların diske indiği bilinemez;
		// Linux'ta ikinci fsync, veri inmemiş olsa bile başarılı dönebilir. Bu
		// yüzden yeniden denenmez: depo, yeniden açılıp kurtarmadan geçene kadar
		// yeni kayıt almaz.
		d.bozuk = fmt.Errorf("fsync başarısız oldu, depo yeni kayıt almıyor: %w", err)
		return err
	}
	return nil
}

// geriAl, yarıda kalan bir Kaydet'in yazdığı baytları silmektedir (ör. disk
// doldu, ENOSPC). Silinmezse sonraki kayıt yarım kaydın ARDINA eklenir; kurtarma
// da ilk bozuk kayıtta durduğu için ondan sonraki sağlam kayıtları göremezdi.
func (d *DiskDepo) geriAl(sebep error) error {
	err := errors.Join(d.metinDosya.Truncate(d.metinSon), d.vektorDosya.Truncate(d.vektorSon))
	if err != nil && d.bozuk == nil {
		d.bozuk = fmt.Errorf("yarım kayıt geri alınamadı, depo yeni kayıt almıyor: %w", err)
	}
	return errors.Join(sebep, err)
}

// metinKaydiKodla: [id: 8][uzunluk: 4][crc32: 4][metin], little-endian (5.1).
// Başlık ve metin tek dilimde birleştirilir; böylece tek write yeterli olur.
func metinKaydiKodla(id uint64, metin string) []byte {
	b := make([]byte, MetinBaslikBoyu, MetinBaslikBoyu+len(metin))
	b = append(b, metin...)
	binary.LittleEndian.PutUint64(b[0:], id)
	binary.LittleEndian.PutUint32(b[8:], uint32(len(metin))) // bayt sayısı, harf değil (ş = 2 bayt)
	binary.LittleEndian.PutUint32(b[12:], crc32.ChecksumIEEE(b[MetinBaslikBoyu:]))
	return b
}

// vektorKaydiKodla: [id: 8][384 × float32] = 1544 bayt. v zaten little-endian
// float32 baytlarıdır (embedder'dan geldiği gibi), dönüştürülmeden kopyalanır.
func vektorKaydiKodla(id uint64, v []byte) []byte {
	b := make([]byte, 8, VektorKayitBoyu)
	binary.LittleEndian.PutUint64(b, id)
	return append(b, v...)
}

// ═══ 4. OKUMA ═══════════════════════════════════════════════════════════════

// Getir, id'ye ait metni döndürmektedir. Çağıran: sunucu.go (gRPC Getir).
// Dosya taranmaz: haritadan ofset bulunur, doğrudan oradan okunur.
func (d *DiskDepo) Getir(id uint64) (string, bool, error) {
	// RLock: birçok Getir aynı anda çalışabilir. Okuma bitene kadar
	// tutulur ki Kapat dosyayı okumanın ortasında kapatmasın.
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.metinDosya == nil {
		return "", false, errKapali
	}
	ofset, var_ := d.ofset[id]
	if !var_ {
		return "", false, nil // hata değil: kayıt bu düğümde yok
	}
	metin, err := d.metinOku(ofset)
	if err != nil {
		return "", false, err
	}
	return metin, true, nil
}

// metinOku, metin.dat'ta verilen ofsetteki kaydın metnini okumaktadır. Çağıran:
// Getir ve Ara (sonuçların metni için). Kilit ALMAZ; çağıran d.mu'yu tutuyor
// olmalıdır (aynı RWMutex'te iç içe RLock kilitlenmeye yol açabilir).
//
// ReadAt → pread64: ofset çağrının içinde verilir. lseek + read kullanılsaydı
// ortak dosya konumu değişirdi ve eşzamanlı iki okuma birbirini bozardı.
func (d *DiskDepo) metinOku(ofset int64) (string, error) {
	baslik := make([]byte, MetinBaslikBoyu)
	if _, err := d.metinDosya.ReadAt(baslik, ofset); err != nil {
		return "", err
	}
	uzunluk := binary.LittleEndian.Uint32(baslik[8:])
	if uzunluk == 0 || uzunluk > AzamiMetin {
		return "", fmt.Errorf("metin.dat ofset %d: başlık bozuk", ofset)
	}
	metin := make([]byte, uzunluk)
	if _, err := d.metinDosya.ReadAt(metin, ofset+MetinBaslikBoyu); err != nil {
		return "", err
	}
	// Açılıştan sonra da disk bozulabilir. Yanlış metin döndürmektense hata
	// dönülür; koordinatör öteki kopyayı dener.
	if crc32.ChecksumIEEE(metin) != binary.LittleEndian.Uint32(baslik[12:]) {
		return "", fmt.Errorf("metin.dat ofset %d: CRC uyuşmuyor", ofset)
	}
	return string(metin), nil
}

// ═══ 5. ARAMA (arama.go) ═══════════════════════════════════════════════════════

// Ara ve mmap eşlemesi arama.go dosyasındadır.
