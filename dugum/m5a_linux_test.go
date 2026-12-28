package dugum

// ÜYE 1 (KUBRA): M5 (a) ölçümü (bonus). Teslim edilen kodu (disk.go) değiştirmez.
//
//	go test -run xxx -bench M5a -benchtime 1000x -count 3 ./dugum/
//
// metin.dat biçimindeki kayıtlar geçici bir dosyaya art arda yazılır ve her
// kayıttan sonra diske inmesi beklenir. İki soruya cevap aranır:
//
//	yazma     başlık ve metin iki write ile mi, tek writev ile mi yazılmalı?
//	esitleme  fsync yerine fdatasync, yer önceden ayrılınca hızlanıyor mu?
//
// Dosyanın adı _linux_test.go ile bittiği için yalnızca Linux'ta derlenir:
// fdatasync ve fallocate macOS'ta bu adlarla yoktur.

import (
	"io"      // ErrShortWrite
	"os"      // Create
	"syscall" // Fdatasync, Fallocate
	"testing"

	"golang.org/x/sys/unix" // Writev
)

// ─── kaydı yazmanın üç yolu ───

func ikiWrite(f *os.File, kayit []byte) error {
	if _, err := f.Write(kayit[:MetinBaslikBoyu]); err != nil {
		return err
	}
	_, err := f.Write(kayit[MetinBaslikBoyu:])
	return err
}

func tekWritev(f *os.File, kayit []byte) error {
	n, err := unix.Writev(int(f.Fd()), [][]byte{kayit[:MetinBaslikBoyu], kayit[MetinBaslikBoyu:]})
	if err == nil && n != len(kayit) {
		err = io.ErrShortWrite
	}
	return err
}

// tekWrite, disk.go'nun yaptığıdır: başlık ve metin zaten tek dilimdedir.
func tekWrite(f *os.File, kayit []byte) error {
	_, err := f.Write(kayit)
	return err
}

// ─── diske inmesini beklemenin yolları ───

func fsyncYap(f *os.File) error     { return syscall.Fsync(int(f.Fd())) }
func fdatasyncYap(f *os.File) error { return syscall.Fdatasync(int(f.Fd())) }
func bekleme(*os.File) error        { return nil } // yalnızca ölçüm için

// ─── ölçümden önce dosyayı hazırlama ───

func bosDosya(*os.File, int64) error { return nil }

// yerAyir, dosyayı fallocate ile baştan büyütür. Boy artık değişmez, ama ayrılan
// bloklar "henüz yazılmadı" diye işaretlidir.
func yerAyir(f *os.File, boy int64) error {
	return syscall.Fallocate(int(f.Fd()), 0, 0, boy)
}

// sifirYaz, yer ayırmakla kalmaz, bütün bloklara gerçekten sıfır yazar.
func sifirYaz(f *os.File, boy int64) error {
	_, err := f.WriteAt(make([]byte, boy), 0) // dosyanın yazma konumu 0'da kalır
	return err
}

func BenchmarkM5a(b *testing.B) {
	for _, o := range []struct {
		ad      string
		hazirla func(*os.File, int64) error
		yaz     func(*os.File, []byte) error
		esitle  func(*os.File) error
	}{
		{"yazma/iki-write", bosDosya, ikiWrite, fsyncYap},
		{"yazma/writev", bosDosya, tekWritev, fsyncYap},
		{"yazma/tek-write", bosDosya, tekWrite, fsyncYap},
		{"yazma-fsyncsiz/iki-write", bosDosya, ikiWrite, bekleme},
		{"yazma-fsyncsiz/writev", bosDosya, tekWritev, bekleme},
		{"yazma-fsyncsiz/tek-write", bosDosya, tekWrite, bekleme},

		{"esitleme/fsync", bosDosya, tekWrite, fsyncYap},
		{"esitleme/fdatasync", bosDosya, tekWrite, fdatasyncYap},
		{"esitleme/fallocate+fsync", yerAyir, tekWrite, fsyncYap},
		{"esitleme/fallocate+fdatasync", yerAyir, tekWrite, fdatasyncYap},
		{"esitleme/sifirli+fdatasync", sifirYaz, tekWrite, fdatasyncYap},
	} {
		b.Run(o.ad, func(b *testing.B) {
			f, err := os.Create(b.TempDir() + "/metin.dat")
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			kayit := metinKaydiKodla(1, "Draven taş kuleden kırk düğümlü beyaz kuşağı çalıp kaçtı.")
			if err := o.hazirla(f, int64(b.N*len(kayit))); err != nil {
				b.Fatal(err)
			}
			if err := f.Sync(); err != nil { // hazırlık ölçüme karışmasın
				b.Fatal(err)
			}

			b.ResetTimer()
			for range b.N {
				if err := o.yaz(f, kayit); err != nil {
					b.Fatal(err)
				}
				if err := o.esitle(f); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "kayit/sn")

			// Hızlı ama yanlış yazan bir sürümü ölçmeyelim: hepsi okunabilmeli.
			boy, err := boyut(f)
			if err != nil {
				b.Fatal(err)
			}
			if k, err := metinleriTara(f, boy); err != nil || len(k) != b.N {
				b.Fatalf("%d kayıt yazıldı, %d kayıt okundu (%v)", b.N, len(k), err)
			}
		})
	}
}
