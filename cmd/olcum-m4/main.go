// olcum-m4: M4 ölçümü (bonus). ASK 10, 1, 3 ve 5 düğümle ne kadar sürüyor?
//
// Repo klasöründe, sysprog-go konteynerinin içinde çalıştırınız:
//
//	go run ./cmd/olcum-m4                   düğüm başına 200.000 kayıt
//	go run ./cmd/olcum-m4 -dugum-basina 1000 -n 10     hızlı deneme
//
// İKİ SORU SORULUYOR
//
//	A) Toplam kayıt sabit, düğümlere eşit bölünüyor: düğüm artınca ASK hızlanıyor mu?
//	B) Düğüm başına kayıt sabit, toplam büyüyor: ASK aynı sürede kalıyor mu?
//
// NASIL? Her durum için boş bir geçici klasörde yeni bir küme kurulur. Koordinatör
// ve düğümler, asıl programların (cmd/koordinator, cmd/dugum) ayrı process'leridir.
// Süreyi hazır yuk aracı ölçer. Asıl kümenize ve verinize dokunulmaz.
//
// Kayıtlar ADD ile değil, doğrudan dosyalara yazılır. ADD her kayıtta fsync
// beklediği için yüz binlerce kayıt saatler sürerdi (toplu-yukle ile aynı neden).
// Koordinatörün katalog.log dosyası da yazılır, yoksa koordinatör sonuçları
// "katalogda yok" diye atardı.
//
// KOPYA=1 kullanılır. Böylece bir kayıt tek düğümde durur ve "düğüm başına kayıt"
// tam olarak toplam / düğüm sayısı olur. R=2'de 1 düğümlü küme zaten kayıt kabul etmez.
package main

import (
	"bufio"           // NewWriterSize
	"encoding/binary" // LittleEndian
	"flag"            // Int, Parse
	"fmt"             // Printf, Sprintf
	"hash/crc32"      // ChecksumIEEE
	"log"             // Fatal
	"math"            // Sqrt
	"math/rand/v2"    // New, NewPCG
	"net"             // DialTimeout
	"os"              // MkdirTemp, Create
	"os/exec"         // Command
	"path/filepath"   // Join
	"regexp"          // MustCompile
	"runtime"         // NumCPU
	"strconv"         // ParseFloat
	"strings"         // Contains
	"time"            // Sleep

	"vektordeposu/dugum"  // MetinBaslikBoyu
	"vektordeposu/vektor" // Boyut, Kodla
)

const (
	istemciAdres = "127.0.0.1:17000"
	kumeAdres    = "127.0.0.1:17001"
	tekrar       = 3
)

var dugumSayilari = []int{1, 3, 5}

// durum, ölçülen bir kümedir: kaç düğüm, toplam kaç kayıt.
type durum struct{ dugum, toplam int }

func main() {
	basina := flag.Int("dugum-basina", 200_000, "B ölçümünde düğüm başına kayıt (A'da toplam bunun 3 katıdır)")
	n := flag.Int("n", 100, "her tekrarda gönderilecek ASK sayısı")
	flag.Parse()
	log.SetFlags(0)
	if *basina < 5 || *n < 1 {
		log.Fatal("-dugum-basina en az 5, -n en az 1 olmalı")
	}
	*basina -= *basina % 5 // A'nın toplamı 1, 3 ve 5'e tam bölünsün

	gecici, err := os.MkdirTemp("", "olcum-m4-")
	if err != nil {
		log.Fatal(err)
	}
	err = olc(gecici, *basina, *n)
	os.RemoveAll(gecici) // log.Fatal defer'leri çalıştırmaz, bu yüzden önce siliyoruz
	if err != nil {
		log.Fatal("HATA: ", err)
	}
}

func olc(gecici string, basina, n int) error {
	fmt.Printf("işlemci: %s, konteynerin gördüğü çekirdek: %d\n", islemciAdi(), runtime.NumCPU())
	bin := filepath.Join(gecici, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		return err
	}
	derle := exec.Command("go", "build", "-buildvcs=false", "-o", bin+"/",
		"./cmd/koordinator", "./cmd/dugum", "./cmd/yuk", "./cmd/sahte-embedder")
	if c, err := derle.CombinedOutput(); err != nil {
		return fmt.Errorf("derlenemedi (repo klasöründe misiniz?): %v\n%s", err, c)
	}

	sabitToplam := 3 * basina
	sonuclar := map[durum][]float64{} // her tekrarın ortalama gecikmesi, ms
	ilkCevap := map[int]string{}      // toplam kayıt → ilk ölçülen kümenin cevapları
	for _, toplamSabit := range []bool{true, false} {
		for _, d := range dugumSayilari {
			du := durum{d, d * basina}
			if toplamSabit {
				du.toplam = sabitToplam
			}
			if sonuclar[du] != nil {
				continue // 3 düğüm iki tabloda da aynı kümedir
			}
			sureler, cevap, err := kumeyiOlc(gecici, bin, du, n)
			if err != nil {
				return fmt.Errorf("%d düğüm, %d kayıt: %w", du.dugum, du.toplam, err)
			}
			sonuclar[du] = sureler
			// Aynı kayıtlar kaç düğüme bölünürse bölünsün cevap aynı olmalıdır.
			// Hızlı ama yanlış cevap veren bir kümeyi ölçmüş olmayalım.
			if ilk, var_ := ilkCevap[du.toplam]; var_ && ilk != cevap {
				return fmt.Errorf("%d düğümün cevapları farklı:\n%s\nbeklenen:\n%s", du.dugum, cevap, ilk)
			}
			ilkCevap[du.toplam] = cevap
		}
	}

	fmt.Printf("\n===== A) Toplam %d kayıt, düğümlere eşit bölünmüş =====\n", sabitToplam)
	tablo(sonuclar, func(d int) durum { return durum{d, sabitToplam} })
	fmt.Printf("\n===== B) Düğüm başına %d kayıt, toplam büyüyor =====\n", basina)
	tablo(sonuclar, func(d int) durum { return durum{d, d * basina} })
	fmt.Println("\nM4 BITTI")
	return nil
}

// tablo, README'ye yapıştırılabilecek bir Markdown tablosu basmaktadır.
func tablo(sonuclar map[durum][]float64, sec func(int) durum) {
	fmt.Println("| Düğüm | Düğüm başına kayıt | Toplam kayıt | 3 tekrar (ms) | Ortalama (ms) | 1 düğümün kaç katı |")
	fmt.Println("|---|---|---|---|---|---|")
	bir := ortalama(sonuclar[sec(1)])
	for _, d := range dugumSayilari {
		du := sec(d)
		s := sonuclar[du]
		var parca []string
		for _, x := range s {
			parca = append(parca, fmt.Sprintf("%.1f", x))
		}
		fmt.Printf("| %d | %d | %d | %s | %.1f | %.2f |\n", d, du.toplam/d, du.toplam,
			strings.Join(parca, " / "), ortalama(s), ortalama(s)/bir)
	}
}

func ortalama(x []float64) float64 {
	var t float64
	for _, v := range x {
		t += v
	}
	return t / float64(len(x))
}

// ==================== Tek bir kümeyi kurup ölçme ====================

var gecikme = regexp.MustCompile(`Gecikme \(ms\):\s+ort ([0-9.]+)`)

// kumeyiOlc, kümeyi kurar, ısıtır, ölçer ve kapatır. cevap, sabit üç sorunun
// sonuçlarıdır; farklı düğüm sayılarını karşılaştırmak içindir.
func kumeyiOlc(gecici, bin string, du durum, n int) (sureler []float64, cevap string, err error) {
	fmt.Printf("\n----- %d düğüm, düğüm başına %d, toplam %d kayıt -----\n", du.dugum, du.toplam/du.dugum, du.toplam)
	klasor, err := os.MkdirTemp(gecici, "kume-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(klasor)
	basla := time.Now()
	if err := veriYaz(klasor, du); err != nil {
		return nil, "", err
	}
	fmt.Printf("veri %.0f sn'de yazıldı\n", time.Since(basla).Seconds())

	// Process'ler, bu fonksiyon nasıl biterse bitsin kapatılır.
	var calisan []*exec.Cmd
	defer func() {
		for _, c := range calisan {
			c.Process.Kill()
			c.Wait()
		}
	}()
	baslat := func(ad string, args ...string) error {
		gunluk, err := os.Create(filepath.Join(klasor, ad+".log"))
		if err != nil {
			return err
		}
		defer gunluk.Close() // çocuk process kendi kopyasını kullanır
		c := exec.Command(filepath.Join(bin, args[0]), args[1:]...)
		c.Env = append(os.Environ(), "KOPYA=1", "YERLESIM=shard", "URETICI=",
			"EMBEDDER="+filepath.Join(bin, "sahte-embedder"), "VERI="+filepath.Join(klasor, "koordinator"))
		c.Stdout, c.Stderr = gunluk, gunluk
		if err := c.Start(); err != nil {
			return err
		}
		calisan = append(calisan, c)
		return nil
	}
	if err := baslat("koordinator", "koordinator", "-conf", "kume.conf",
		"-istemci", istemciAdres, "-kume", kumeAdres); err != nil {
		return nil, "", err
	}
	if err := bekle(30*time.Second, func() bool { _, err := sor("STATS"); return err == nil }); err != nil {
		return nil, "", fmt.Errorf("koordinatör açılmadı: %w\n%s", err, gunlukler(klasor))
	}
	for i := 1; i <= du.dugum; i++ {
		ad := fmt.Sprintf("dugum-%d", i)
		if err := baslat(ad, "dugum", "-ad", ad, "-koordinator", kumeAdres,
			"-dinle", fmt.Sprintf("127.0.0.1:%d", 17100+i),
			"-veri", filepath.Join(klasor, ad), "-depo", "disk"); err != nil {
			return nil, "", err
		}
	}

	// Her düğüm CANLI olmalı ve kendi payının tamamını açmış olmalı.
	var stats string
	hazir := func() bool {
		stats, _ = sor("STATS")
		return strings.Count(stats, fmt.Sprintf(" CANLI %d\n", du.toplam/du.dugum)) == du.dugum
	}
	if err := bekle(3*time.Minute, hazir); err != nil {
		return nil, "", fmt.Errorf("düğümler hazır olmadı: %w\n%s\n%s", err, stats, gunlukler(klasor))
	}
	fmt.Print(stats)

	yuk := func(n int) (string, error) {
		c, err := exec.Command(filepath.Join(bin, "yuk"), "-adres", istemciAdres,
			"sor", "-n", strconv.Itoa(n), "-k", "10").CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("yuk: %v\n%s", err, c)
		}
		// Bir düğüm bile cevap vermediyse süre eksik işi ölçer.
		beklenen := regexp.MustCompile(fmt.Sprintf(`cevap veren %d/%d\s+%d\n`, du.dugum, du.dugum, n))
		if !beklenen.Match(c) {
			return "", fmt.Errorf("her ASK'e bütün düğümler cevap vermedi:\n%s\n%s", c, gunlukler(klasor))
		}
		return string(c), nil
	}
	if _, err := yuk(20); err != nil { // ısınma: veriler sayfa önbelleğine ve eşlemeye girsin
		return nil, "", err
	}
	for i := 1; i <= tekrar; i++ {
		c, err := yuk(n)
		if err != nil {
			return nil, "", err
		}
		m := gecikme.FindStringSubmatch(c)
		if m == nil {
			return nil, "", fmt.Errorf("yuk çıktısında gecikme bulunamadı:\n%s", c)
		}
		ms, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return nil, "", err
		}
		sureler = append(sureler, ms)
		for _, satir := range strings.Split(c, "\n") {
			if strings.HasPrefix(satir, "Gecikme") {
				fmt.Printf("%d. tekrar  %s\n", i, satir)
			}
		}
	}

	for _, soru := range []string{"Demirci limanda ne sattı?", "Genç çoban dağ yolunda ne buldu?", "Kraliçe nerede?"} {
		c, err := sor("ASK 10 " + soru)
		if err != nil {
			return nil, "", err
		}
		// İlk satırda düğüm sayısı yazar (RESULTS 10 3/3), o karşılaştırılmaz.
		ilk, kalan, _ := strings.Cut(c, "\n")
		if !strings.HasPrefix(ilk, "RESULTS 10 ") {
			return nil, "", fmt.Errorf("beklenmeyen cevap: %s", ilk)
		}
		cevap += kalan
	}
	return sureler, cevap, nil
}

// sor, koordinatöre tek komut gönderip bütün cevabı döndürmektedir.
func sor(komut string) (string, error) {
	c, err := net.DialTimeout("tcp", istemciAdres, time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := fmt.Fprintf(c, "%s\nQUIT\n", komut); err != nil {
		return "", err
	}
	var b strings.Builder
	s := bufio.NewScanner(c)
	for s.Scan() {
		if s.Text() == "BYE" {
			return b.String(), nil
		}
		b.WriteString(s.Text() + "\n")
	}
	return "", fmt.Errorf("cevap yarım kaldı: %v", s.Err())
}

func bekle(sure time.Duration, tamam func() bool) error {
	for son := time.Now().Add(sure); time.Now().Before(son); time.Sleep(300 * time.Millisecond) {
		if tamam() {
			return nil
		}
	}
	return fmt.Errorf("%v içinde olmadı", sure)
}

// gunlukler, hata mesajına eklemek için her günlüğün sonunu döndürmektedir.
func gunlukler(klasor string) string {
	var b strings.Builder
	yollar, _ := filepath.Glob(filepath.Join(klasor, "*.log"))
	for _, y := range yollar {
		icerik, _ := os.ReadFile(y)
		fmt.Fprintf(&b, "--- %s\n%s", filepath.Base(y), icerik[max(0, len(icerik)-1000):])
	}
	return b.String()
}

func islemciAdi() string {
	b, _ := os.ReadFile("/proc/cpuinfo")
	if m := regexp.MustCompile(`model name\s*:\s*(.+)`).FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return runtime.GOARCH // Mac'teki Docker işlemcinin adını vermiyor
}

// ==================== Veriyi yazma ====================

// veriYaz, düğümlerin metin.dat ve vektor.dat dosyalarını ve koordinatörün
// katalog.log dosyasını yazmaktadır (biçimler: ödev metni 5.1 ve yerlesim.go).
// Kayıtlar düğümlere sırayla dağıtılır, bu yüzden paylar tam eşittir. Rastgele
// sayıların tohumu sabittir: aynı id her kümede aynı vektörü alır.
func veriYaz(klasor string, du durum) (err error) {
	var dosyalar []*os.File
	var yazicilar []*bufio.Writer
	ac := func(parca ...string) *bufio.Writer {
		yol := filepath.Join(append([]string{klasor}, parca...)...)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(yol), 0o755)
		}
		var f *os.File
		if err == nil {
			f, err = os.Create(yol)
		}
		if err != nil {
			return nil
		}
		w := bufio.NewWriterSize(f, 1<<20)
		dosyalar, yazicilar = append(dosyalar, f), append(yazicilar, w)
		return w
	}
	defer func() {
		for _, f := range dosyalar {
			f.Close()
		}
	}()
	katalog := ac("koordinator", "katalog.log")
	metinler, vektorler := make([]*bufio.Writer, du.dugum), make([]*bufio.Writer, du.dugum)
	for i := range du.dugum {
		ad := fmt.Sprintf("dugum-%d", i+1)
		metinler[i], vektorler[i] = ac(ad, "metin.dat"), ac(ad, "vektor.dat")
	}
	if err != nil {
		return err
	}

	// bufio.Writer ilk hatayı saklar ve Flush'ta döndürür, her Write'a bakmıyoruz.
	r := rand.New(rand.NewPCG(1, 0))
	le := binary.LittleEndian
	for id := uint64(1); id <= uint64(du.toplam); id++ {
		i := int((id - 1) % uint64(du.dugum))
		metin := fmt.Sprintf("Kayıt %d: şövalye kuleye çıktı.", id)

		// metin.dat: [id: 8][uzunluk: 4][crc32: 4][metin]
		b := make([]byte, 0, dugum.MetinBaslikBoyu+len(metin))
		b = le.AppendUint64(b, id)
		b = le.AppendUint32(b, uint32(len(metin)))
		b = le.AppendUint32(b, crc32.ChecksumIEEE([]byte(metin)))
		metinler[i].Write(append(b, metin...))

		// vektor.dat: [id: 8][384 × float32]
		vektorler[i].Write(le.AppendUint64(nil, id))
		vektorler[i].Write(vektor.Kodla(birimVektor(r)))

		// katalog.log: [id: 8][adet: 4][crc32: 4][düğüm kimliği: 4], crc kendisi hariç
		k := le.AppendUint32(le.AppendUint64(nil, id), 1)
		kimlik := le.AppendUint32(nil, uint32(i+1))
		crc := crc32.Update(crc32.ChecksumIEEE(k), crc32.IEEETable, kimlik)
		katalog.Write(append(le.AppendUint32(k, crc), kimlik...))
	}
	for i, w := range yazicilar {
		if err := w.Flush(); err != nil {
			return err
		}
		// Diske yazma ölçüm sırasında sürüp süreyi bozmasın.
		if err := dosyalar[i].Sync(); err != nil {
			return err
		}
	}
	return nil
}

// birimVektor, rastgele yönde, uzunluğu 1 olan bir vektör üretmektedir (toplu-yukle
// ile aynı yöntem).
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
