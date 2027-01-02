# Dağıtık Vektör Deposu

Sistem Programlama 2026–2027 dönem ödevi, dört kişilik grup çalışması.


## Ödev Sahipleri

| Öğrenci No | Ad Soyad |
|---|---|
| 22060356 | Duru Macit |
| 24060395 | Kübra Karahüseyin |
| 24060403 | Deniz Memiş |
| 24060408 | Çiğdem Özdemir |


Projede cümleleri anlamlarına göre arayabilen bir depo var. Kayıtlar tek bilgisayarda değil, birden fazla düğümde tutuluyor. Amaç, bir düğüm aniden kapansa bile `OK` cevabı verilmiş hiçbir kaydın kaybolmaması.

## 1. Mimari ve tasarım kararları

### 1.1 Diske yazma ve kurtarma (Kubra)

Kod: `dugum/disk.go`, testler: `dugum/disk_test.go`

Şablonda gelen `BellekDepo` kayıtları sadece RAM'de tutuyordu, yani program kapanınca her şey gidiyordu. `DiskDepo` ise her kaydı iki dosyaya yazıyor:

- `metin.dat`: id, metnin uzunluğu, CRC32 ve metnin kendisi
- `vektor.dat`: id ve 384 sayılık vektör. Her kayıt 1544 bayt.

**Yazma sırası.** Bir kayıt gelince sırayla şunlar oluyor:

1. Metin `metin.dat` dosyasının sonuna yazılıyor, sonra `fsync` yapılıyor.
2. Vektör `vektor.dat` dosyasının sonuna yazılıyor, sonra `fsync` yapılıyor.
3. Ancak bundan sonra koordinatöre onay gidiyor.

`write` veriyi hemen diske indirmiyor, önce işletim sisteminin belleğine koyuyor. Diske indiğinden emin olmak için `fsync` gerekiyor.

Önce metni yazıyoruz, çünkü arama kaydı `vektor.dat` içinde bulup metnini `metin.dat` dosyasından okuyacak. Bu sırayla, diskteki her vektörün metni de mutlaka oluyor. Tersi olsaydı çökmeden sonra metni olmayan bir vektör kalabilirdi.

Aynı id ikinci kez gelirse diske tekrar yazmadan başarılı dönüyoruz. Koordinatör cevabı alamayıp aynı isteği yeniden gönderebilir, bu durumda kayıt iki kez yazılmamalı.

**Açılışta kurtarma.** Düğüm açılırken `metin.dat` baştan okunuyor ve her metnin CRC32 değeri kontrol ediliyor. Sonda yarım ya da bozuk kayıt varsa `ftruncate` ile kesiliyor. Bu sırada bellekte "hangi id dosyanın neresinde" bilgisini tutan bir harita kuruluyor. `Getir` bu haritayla kaydı dosyayı taramadan, doğrudan yerinden okuyor.

**İki dosyadaki kayıt sayısı farklıysa.** Program tam iki yazmanın arasında ölürse metin yazılmış, vektör yazılmamış olabilir. Bu durumda **iki dosyada da tam olan kayıtları tutuyoruz, fazlasını kesiyoruz.** Kesilen kayda daha `OK` denmediği için verilen söz bozulmuyor.

Kayıtlar sırayla yazıldığı için bir çökme en fazla **bir kayıtlık** fark bırakabilir. Fark daha büyükse sebep çökme değildir, dosyanın ortası bozulmuş olabilir. O zaman düğüm hata verip açılmıyor ve hiçbir şey silmiyor. Bozuk yerden sonrasını kesseydik `OK` verilmiş sağlam kayıtları da silmiş olurduk.

**Son vektör yarım kaldıysa.** Vektör yazılmış ama `fsync` bitmeden elektrik kesilmiş olabilir. O zaman `vektor.dat` uzamış, ama son kaydın içi sıfır kalmış olabilir. Açılışta son kaydın iki dosyadaki id'sini karşılaştırıyoruz, tutmuyorsa o kaydı iki dosyadan da kesiyoruz. `fsync` bitmediği için bu kayda `OK` verilmemişti. Önceki sürümde düğüm bu durumda hata verip açılmıyordu. Ortadaki bir kayıtta id tutmuyorsa hâlâ hiçbir şey silmeden hata veriyoruz, çünkü bir vektörün `fsync`'i bitmeden sonraki kayda geçmiyoruz. Bu durum `kill -9` ile oluşmaz, çünkü işletim sistemi ayakta kalır ve veriyi belleğinde tutar.

Bir istisna var: `metin.dat` dosyasının sadece son kaydı bozulmuşsa o kayıt, vektörü tam olsa bile siliniyor. Bu kayda `OK` verilmiş olabilir. Ödev sondaki bozuk kaydın kesilmesini istediği için böyle yaptık. `R=2` olduğunda kaydın diğer kopyası başka bir düğümde duruyor olacak.

**Kalan kayıtlar açılışta `fsync` ediliyor.** İlk sürümde `fsync` sadece dosyanın sonu kesildiyse yapılıyordu, son kayıt tam görünüyorsa diskte olduğunu varsaymış oluyorduk. Ama düğüm `write` ile `fsync` arasında `kill -9` ile ölürse kayıt tam görünür, oysa sadece işletim sisteminin belleğinde olabilir. Koordinatör aynı id'yi tekrar gönderince düğüm "zaten var" deyip onay veriyordu. Hemen ardından elektrik kesilseydi onaylanmış kayıt kaybolabilirdi. Artık düğüm kayıtları kabul etmeden önce iki dosyayı da `fsync` ediyor. Bu, kayıt hızını etkilemiyor, sadece her açılışta iki `fsync` ekliyor.

**İki kilit kullanıyoruz.** `yazma` kilidi aynı anda tek kaydın dosyalara yazılmasını sağlıyor. `mu` kilidi ise bellekteki haritayı koruyor ve çok kısa tutuluyor. Tek kilit olsaydı her `fsync` sırasında okumalar da beklerdi.

**Yazma hata verirse.** Örneğin disk dolarsa yarım kalan kısım geri siliniyor. `fsync` hata verirse verinin ne kadarının diske indiğini bilemiyoruz, bu yüzden düğüm yeniden açılana kadar yeni kayıt kabul etmiyor.

**Bilinen sınır: vektörün CRC'si yok.** Ödevdeki dosya biçiminde CRC yalnızca metin için var. `vektor.dat` içinde bir kaydın id'si bozulursa açılışta iki dosyanın id'leri karşılaştırıldığı için bunu anlıyoruz. Ama vektörün sayıları diskte bozulursa düğüm bunu fark etmiyor, o kaydın skoru yanlış çıkabilir. Elektrik kesintisinde son vektörün id'si yazılıp yalnızca sayılarının bir kısmı sıfır kaldıysa bunu da göremeyiz. Biçimi değiştirmedik, çünkü ödevde baytlarına kadar verilmiş. İki durum da `kill -9` ile oluşmaz.

### 1.2 `mmap` ile arama ve eşlemenin büyütülmesi (Çiğdem)

Kod: `dugum/arama.go`, testler: `dugum/arama_test.go`, T5 verisini üreten program: `cmd/toplu-yukle`

**Arama.** `Ara`, soru vektörünü `vektor.dat` içindeki bütün vektörlerle iç çarpıma sokuyor ve en yüksek `k` skoru döndürüyor. Dosyayı `read` ile okumuyoruz, `mmap` ile belleğe eşliyoruz. Böylece 1.000.000 kayıtta her arama için 1,5 GB veriyi kopyalamak gerekmiyor. Metinler tarama bittikten sonra, yalnızca kazanan `k` kayıt için `metin.dat` dosyasından okunuyor.

**En iyi k.** Bütün skorları sıralamak yerine adayları 4096'lık bir tamponda tutuyoruz. Tampon dolunca `vektor.EnIyiK` ile `k` taneye iniyor, `k`. skordan düşük kayıtlar bundan sonra tampona alınmıyor.

**Skor her işlemcide aynı.** 4 bilgisayarlı denememizde bir düğüm ölünce 20 sorunun 2'sinde `ASK 10` sonucu değişti, kayıt kaybı yoktu. Nedeni, `vektor.IcCarpim`'deki `t += a[i] * b[i]` satırı: Go bunu Apple M işlemcide tek yuvarlamalı FMA komutuna çeviriyor, Intel/AMD'de çarpmayı ve toplamayı ayrı yuvarlıyor. Aynı kaydın iki kopyası farklı işlemcilerdeyse skorlar son basamaklarda farklı çıkabiliyor. Bu yüzden `arama.go` kendi `icCarpim` fonksiyonunu kullanıyor: `t += float32(a[i] * b[i])`. Açık çevrim Go'nun iki işlemi birleştirmesini engelliyor. Hazır `vektor.go` dosyasını değiştirmedik.

**Eşlemenin büyütülmesi.** Eşlemeyi dosyadan büyük açıyoruz (en az 1024 kayıtlık, sonra kayıt sayısının iki katı). Dosya büyüdükçe yeni kayıtlar aynı eşlemede görünüyor. Pay bitince iki katı büyüklükte yeni bir eşleme açılıyor. Dosyanın sonundan ötesine dokunmak `SIGBUS` hatası verir, bu yüzden arama her zaman kayıt sayısında duruyor.

Büyütmeyi `Kaydet` içinde değil, ihtiyaç olunca `Ara` içinde yapıyoruz. `mmap` hata verirse sadece o arama etkileniyor, diske yazılmış sağlam bir kayıt için hata dönülmüyor.

**`Ara` ile `Kaydet` aynı anda.** Tarama sırasında kilit tutulmuyor. Arama, başladığı andaki kayıt sayısını alıyor ve yalnızca o kadar kayda bakıyor. Dosya sadece sona eklendiği için bu kayıtlar değişmiyor. Eşleme yenilenirse eskisi, onu kullanan aramalar bitince `munmap` ediliyor.

### 1.3 Shard haritası ve yerleşim stratejisi (Deniz)

Kod: `koordinator/yerlesim.go`, testler: `koordinator/yerlesim_test.go`

Şablonda gelen `BasitYerlesim` her kaydı rastgele tek bir düğüme yazıyordu, o düğüm ölünce kayıt okunamıyordu. `ShardYerlesim` her kaydı `R` farklı düğüme yazıyor (`kume.conf` dosyasında `KOPYA=2`). Kullanmak için aynı dosyada `YERLESIM=shard` olmalı.

**Shard haritası.** Bir kaydın yeri iki adımda bulunuyor:

1. **id → shard:** id karıştırılıp (`splitmix64`) 4096'ya bölümünden kalan alınıyor. Karıştırma sayesinde ardışık ya da hep çift gelen id'ler aynı shard'larda yığılmıyor.
2. **shard → düğüm:** Her düğüme o shard için bir puan hesaplanıyor, puanı en yüksek `R` canlı düğüm seçiliyor. Bu yöntemin adı rendezvous hashing.

Shard sayısını düğüm sayısından çok büyük seçtik. Her düğüme yüzlerce shard düştüğü için küçük şans farkları birbirini götürüyor ve yük dengeli dağılıyor.

Haritayı ayrı bir dosyada saklamıyoruz. Aynı shard ve aynı düğüm her zaman aynı puanı verdiği için koordinatör yeniden başlayınca aynı harita tekrar hesaplanıyor. Gereken düğüm kimlikleri zaten `uyeler.txt` dosyasında duruyor.

**Düğüm sayısı değişirse.** `shard % düğüm sayısı` kullansaydık bir düğüm eklenince neredeyse bütün shard'ların yeri değişirdi. Bizim yöntemde ölen düğümün shard'ları sıradaki düğüme geçiyor, yeni katılan düğüm de yalnızca puanının en yüksek `R` arasına girdiği shard'ları alıyor. Eski kayıtlar taşınmıyor. Harita yeni kayıtların yerini belirliyor, eski kayıtların hangi düğümlerde olduğu katalogda yazıyor.

Bir düğüm ölünce üzerindeki kayıtların kopya sayısı bire düşüyor, çünkü kayıtları başka düğüme yeniden kopyalamıyoruz (ödevde bonus). Düğüm geri gelince kopya sayısı yine iki oluyor.

**ADD.** Kayıt seçilen `R` düğüme aynı anda gönderiliyor, her birinin en fazla 3 saniyesi var. Biri başarısız olursa yerine sıradaki canlı düğüm deneniyor. `R` onay gelmeden `OK` verilmiyor, toplanamazsa `ERROR YETERSIZ_KOPYA` dönüyor.

Düğüm "tamam" dedikten sonra metni geri okuyup karşılaştırıyoruz. Sebebi şu: yarım kalmış bir ADD'den sonra aynı id farklı bir metinle gelirse, eski kaydı tutan düğüm yeni metni yazmadan başarılı dönüyor. Kontrol etmeseydik `OK` deyip sonra eski metni gösterirdik. Metin farklıysa o düğümü başarısız sayıyoruz.

**GET.** Kopyalar sırayla deneniyor, önce canlı düğümler. 1 saniyede cevap gelmezse sıradaki kopyaya geçiliyor. Hiçbiri cevap vermezse `ERROR ERISILEMEZ` dönüyor.

**ASK.** En yakın kayıtların hangi düğümde olduğunu önceden bilemeyiz, bu yüzden soru bütün canlı düğümlere aynı anda gönderiliyor. 2 saniyede cevap vermeyen düğüm beklenmiyor. Sonuçlar birleştirilirken iki şey ayıklanıyor:

- Aynı kaydın ikinci kopyası
- Katalogda o düğümde görünmeyen kayıtlar, yani yarım kalmış ADD'lerden kalanlar

Yarım kalmış kayıtlar geçerli sonuçların yerini kapmasın diye her düğümden `k` yerine `k + 20` sonuç istiyoruz (en fazla 100).

**Kilit.** Katalogu koruyan kilit yalnızca haritaya bakarken tutuluyor, ağdan cevap beklerken tutulmuyor. Yoksa yavaş bir düğüm bütün istemcileri bekletirdi.

### 1.4 Katalog biçimi ve koordinatörün kurtarılması (Duru)

Kod: `koordinator/yerlesim.go` (6. bölüm), testler: `koordinator/katalog_test.go`, çökme testi: `scripts/cokme-testi.sh`

Katalog, hangi kaydın hangi düğümlerde olduğunu tutuyor. Önceden yalnızca bellekteydi, koordinatör kapanınca bütün kayıtlar unutuluyordu. Şimdi her kayıt `katalog.log` dosyasına da yazılıyor.

**Dosya biçimi.** Kayıtlar arka arkaya duruyor, dosyaya yalnızca sona ekleme yapılıyor. Sayılar little-endian:

| Alan | Boyut | Ne için |
|---|---|---|
| id | 8 bayt | Kaydın numarası |
| adet | 4 bayt | Kaç düğümde kopyası var |
| crc32 | 4 bayt | Kaydın diğer bütün baytlarının özeti |
| düğüm kimlikleri | adet × 4 bayt | Kopyaların durduğu düğümler |

`R=2` iken bir kayıt 24 bayt. Shard haritasını dosyaya yazmıyoruz, çünkü düğüm kimliklerinden yeniden hesaplanıyor (1.3). Düğüm kimliklerini ise her kayıtta saklıyoruz, çünkü yedek düğüm kullanıldıysa kaydın yeri haritadakinden farklı olabiliyor.

**`OK` ne zaman veriliyor?** Sıra şöyle:

1. `R` düğüm kaydı yazdığını onaylıyor.
2. Kayıt `katalog.log` dosyasının sonuna yazılıyor, sonra `fsync` yapılıyor.
3. Kayıt bellekteki kataloga ekleniyor ve istemciye `OK` gidiyor.

Koordinatör 2. adım bitmeden ölürse düğümlerde kopyalar kalabilir. İstemci `OK` almamıştır, kayıt katalogda yoksa kopyalar da hiçbir cevapta görünmez.

**Aynı id ile aynı anda gelen iki ADD.** Eklenmekte olan id'leri ayrı bir listede tutuyoruz. Gelen ADD, id'nin katalogda ya da bu listede olup olmadığına bakıyor, yoksa id'yi listeye ekliyor. Bakma ve ekleme aynı kilidin altında yapıldığı için iki istek birlikte geçemiyor. İkinci istek `ERROR VAR` alıyor. İlk ADD başarısız olursa id listeden çıkıyor ve yeniden denenebiliyor.

**Koordinatörün kurtarılması.** Koordinatör açılırken `katalog.log` baştan okunuyor ve her kaydın CRC32 değeri kontrol ediliyor. Kayıt sonda yarım kalmışsa `ftruncate` ile kesiliyor. Bu kayda daha `OK` denmediği için verilen söz bozulmuyor.

Bozuk yerden sonra sağlam bir kayıt varsa sebep yarım kalan yazma olamaz, dosyanın ortası bozulmuş demektir. O zaman hiçbir şey silinmiyor ve koordinatör hata verip açılmıyor. Oradan kesseydik `OK` verilmiş kayıtları da silerdik.

Koordinatör yeni açıldığında düğümler ilk kalp atışına kadar `OLU` görünüyor. Bu birkaç saniyede ADD `ERROR YETERSIZ_KOPYA` alabilir.

**İki kilit.** `yazma` kilidi `katalog.log` dosyasına aynı anda tek kaydın yazılmasını sağlıyor ve `fsync` boyunca tutuluyor. `mu` kilidi bellekteki katalogu koruyor ve çok kısa tutuluyor. Tek kilit olsaydı GET ve ASK her `fsync`'i beklerdi. Bunun bedeli, eşzamanlı ADD'lerin katalog yazarken sıraya girmesi.

**Yazma hata verirse.** Yarım yazılan kısım geri siliniyor ve `OK` dönülmüyor. `fsync` hata verirse verinin diske inip inmediğini bilemiyoruz, bu yüzden koordinatör yeniden açılana kadar yeni kayıt almıyor.

## 2. Kurulum ve çalıştırma

Docker Desktop yeterli, en az 4 GB bellek ayrılmış olmalı. Windows'ta repo aşağıdaki gibi indirilmeli, yoksa satır sonları değişebiliyor ve scriptler Docker içinde çalışmıyor:

```
git clone -c core.autocrlf=input https://github.com/kubrakhsyn/vektor-deposu.git
cd vektor-deposu
```

Kümeyi başlatmak için:

```
docker compose up --build
```

Kayıtların diske yazılması için `.env` dosyasında `DEPO=disk` olmalı.

Mac'te 7000 portunu AirPlay Alıcısı kullanıyor olabilir. Küme açılırken "address already in use" hatası çıkarsa Sistem Ayarları'ndan kapatılmalı.

Düğümler, `docker-compose.yml` içindeki `healthcheck` ve `depends_on` ayarlarıyla koordinatör hazır olunca başlıyor. Bu ayardan önce, erken açılan bir düğüm adresini `127.0.0.1` olarak bildirip `STATS` çıktısında `CANLI` görünüyor ama kayıt almıyordu. Yine de `127.0.0.1` görünürse küme `docker compose down` ve `docker compose up -d` ile yeniden açılmalı (kayıtlar silinmez).

Diske yazma testlerini çalıştırmak için (PowerShell):

```
docker run --rm -v "${PWD}:/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test -v ./dugum/
```

## 3. Ölçümler

M1, M4, M5(b) ve T5, T2 için yapılan skor düzeltmesinden (`icCarpim`, bkz. 1.2) önce ölçüldü ve sonra tekrarlanmadı. Değişiklik yalnızca iç çarpımın yuvarlanmasıyla ilgili. Mac'te yapılan M1, M5(b) ve T5'te süre biraz değişebilir, çünkü çarpma ve toplama artık tek komutta yapılmıyor. M4 Intel işlemcide ölçüldü, orada Go bu iki işlemi zaten ayrı yapıyordu.

**Özet** (ayrıntılar ve yorumlar aşağıda):

| Ölçüm | Ne ölçüldü? | Sonuç |
|---|---|---|
| M1 | 1.000.000 kayıtta `ASK 10`, sıcak önbellek | `read` 645 ms, `mmap` 437 ms |
| M2 | Saniyedeki `Kaydet` sayısı | `fsync` ile 55,7, `fsync` olmadan 45.181 |
| M3 | 1.000 kayıt ve 100 aramada sistem çağrıları | `fsync` tam 2.000, kayıt başına 2 |
| M4 (bonus) | 600.000 kayıt 1, 3 ve 5 düğüme bölününce `ASK 10` | 134,2 / 44,3 / 33,4 ms |
| M5(a) (bonus) | `writev`, `fdatasync`, `fallocate` | `writev` kazandırmıyor, `fallocate` + `fdatasync` 2,4 kat hızlı |
| M5(b) (bonus) | `madvise` ipuçları | Ölçülebilir fark yok |

### M1: `read` ve `mmap` ile arama süresi (Çiğdem)

**Ortam:** MacBook Pro, Apple M1, 16 GB bellek, dahili Apple SSD, macOS 26.6.2, Docker Desktop 4.96.3 (8 çekirdek, yaklaşık 8 GB bellek ayrılmış)

**Komutlar:** İlki 1.000.000 kayıt (yaklaşık 1,5 GB) üretiyor, ikincisi ölçüyor.

```
docker run --rm -v "$PWD:/kod" -v vektor-go:/go/pkg/mod -v vektor-m1:/m1 -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest run ./cmd/toplu-yukle -n 1000000 -veri /m1/dugum-1
docker run --rm -v "$PWD:/kod" -v vektor-go:/go/pkg/mod -v vektor-m1:/m1 -e M1_KLASOR=/m1/dugum-1 -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test -run xxx -bench M1 -benchtime 5x -count 3 ./dugum/
```

En yakın 10 kayıt arandı. Her satır 3 tekrarın ortalaması, her tekrarda 5 arama var. Page fault sayıları `getrusage` ile, arama başına:

| Önbellek | Yöntem | Süre (3 tekrar) | Ortalama | Minor fault | Major fault |
|---|---|---|---|---|---|
| Sıcak | `read` | 643,5 / 641,8 / 650,7 ms | **645 ms** | 1.415 | 0 |
| Sıcak | `mmap` | 435,8 / 439,1 / 437,5 ms | **437 ms** | 32 | 0 |
| Soğuk | `read` | 770,7 / 723,3 / 746,6 ms | **747 ms** | 1.414 | 0 |
| Soğuk | `mmap` | 454,9 / 454,3 / 458,9 ms | **456 ms** | 1.175 | 1 |

**Yorum:** Sıcak önbellekte `mmap` yaklaşık %32 daha kısa sürüyor. İki yöntemde de tarama kodu aynı, fark okuma yönteminden geliyor: `read` her aramada 1,5 GB veriyi sayfa önbelleğinden bizim belleğimize kopyalıyor, `mmap` kopyalamıyor.

Minor fault sayısı `read`'de yüksek, çünkü her aramada 1,5 GB'lık yeni bir tampon ayrılıyor ve sayfalarına ilk kez dokunuluyor. `mmap`'te eşleme aramalar arasında açık kaldığı için sayfa tablosu zaten dolu. Soğuk ölçümde eşleme yeniden açıldığı için bu sayı artıyor. `read` diskten okurken major fault oluşturmuyor, çünkü diski bekleyen kısım page fault değil, `read` çağrısının kendisi.

**Ölçümün sınırları:** "Soğuk", dosyanın Docker içindeki Linux'un sayfa önbelleğinden `posix_fadvise` ile atılması demek. macOS'un kendi önbelleği boşaltılmadı. Bu yüzden gerçek disk okuması daha yavaş olabilir. Ölçüm sırasında bilgisayar pildeydi ve arka planda yavaş bir indirme sürüyordu.

### M2: `fsync` ile ve `fsync` olmadan kayıt hızı (Kubra)

**Ortam:** Intel Core i5-10210U, KIOXIA EXCERIA SATA SSD, Windows 11 Pro, Docker Desktop 4.103.0 (WSL 2, 11,58 GB bellek)

**Komut:**

```
docker run --rm -v "${PWD}:/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test -run xxx -bench M2 -benchtime 2000x -count 3 ./dugum/
```

Her denemede tek düğüme 2.000 kayıt yazıldı. Sonuçlar saniyedeki `Kaydet` sayısı:

| Deneme | `fsync` ile | `fsync` olmadan |
|---|---|---|
| 1 | 53,4 | 41.592 |
| 2 | 57,8 | 43.818 |
| 3 | 56,0 | 50.132 |
| **Ortalama** | **55,7** | **45.181** |

**Yorum:** `fsync` olmadan yaklaşık 800 kat daha hızlı. Çünkü `fsync` yokken veri sadece belleğe yazılıyor, diskin işini bitirmesi beklenmiyor. `fsync` ile bir kayıt ortalama 18 ms sürüyor. Her kayıtta iki `fsync` olduğu için bu, `fsync` başına yaklaşık 9 ms demek.

**Tekrar (2 Ocak 2027):** M5(a)'da aynı bilgisayarda `fsync` başına yaklaşık 3,2 ms çıkmıştı, burada 9 ms. Farkın nereden geldiğini görmek için M2'yi `-count 5` ile yeniden çalıştırdık, hemen ardından M5(a)'nın düz `fsync` satırını da ölçtük:

| Ölçüm | 5 deneme (kayıt/sn) | Ortalama | `fsync` başına |
|---|---|---|---|
| M2, `fsync` ile (kayıt başına iki `fsync`) | 49,1 / 60,6 / 55,6 / 60,1 / 58,0 | **56,7** | yaklaşık 8,9 ms |
| M2, `fsync` olmadan | 42.323 / 44.889 / 42.512 / 52.820 / 50.015 | **46.512** | - |
| M5(a), düz `fsync` (kayıt başına bir `fsync`) | 132,2 / 113,4 / 79,0 / 102,4 / 114,8 | **108,4** | yaklaşık 9,5 ms |

M2 ilk ölçümle aynı çıktı. Arka arkaya ölçülünce iki testte `fsync` başına süre de birbirine yakın, yani fark `Kaydet` kodundan gelmiyor. Değişen, `fsync`'in o günkü hızı: M5(a)'nın ölçüldüğü gün çoğu deneme daha hızlıydı. Bunun nedenini bulamadık.

**`fsync`'siz sürüm neden kabul edilemez?** Çünkü `OK` dediğimiz anda kayıt henüz diskte olmayabilir. Sadece program `kill -9` ile ölürse veri genelde kaybolmaz, işletim sisteminin belleğinde durur ve sonra diske yazılır. Ama elektrik kesilirse ya da işletim sistemi çökerse o bellek de gider ve `OK` verilmiş kayıtlar kaybolur. Bu yüzden `fsync`'siz sürüm sadece ölçümde kullanılıyor, asıl kodda `fsync` her zaman yapılıyor.

### M3: `strace` ile sistem çağrısı sayıları (Duru)

**Ortam:** MacBook Air 13 inç, Apple M5, 16 GB bellek, dahili Apple SSD, macOS 26.6.2, Docker Desktop 4.102.0

**Komutlar:** Her tekrarda küme sıfırdan açıldı. İki düğüm kullandık, çünkü `R=2` olunca her kayıt iki düğüme de gidiyor ve izlenen düğüm 1.000 kaydın hepsini alıyor.

```
export EMBEDDER=sahte-embedder
docker compose down -v
docker compose up -d koordinator
sleep 5
docker compose up -d --scale dugum=2 koordinator dugum
sleep 10
bash scripts/strace-dugum.sh 1 bash -c "yuk ekle -n 1000 -es 1 && yuk sor -n 100 -k 10"
```

`strace -c -f`, düğüm 1 bu 1.000 ADD ve 100 ASK'ı işlerken çalıştı. En çok yapılan çağrılar ve sayıları:

| Çağrı | 1. tekrar | 2. tekrar | 3. tekrar | Ortalama |
|---|---|---|---|---|
| `futex` | 17.919 | 17.949 | 17.838 | **17.902** |
| `nanosleep` | 13.795 | 14.115 | 13.744 | **13.885** |
| `epoll_pwait` | 10.871 | 10.842 | 10.915 | **10.876** |
| `read` | 9.436 | 9.435 | 9.478 | **9.450** |
| `pread64` | 8.003 | 8.003 | 8.003 | **8.003** |
| `write` | 6.999 | 7.018 | 7.030 | **7.016** |
| `fsync` | 2.000 | 2.000 | 2.000 | **2.000** |
| `mmap` | 25 | 20 | 21 | **22** |
| Bütün çağrılar | 69.649 | 70.070 | 69.638 | **69.786** |

**Yorum:** Önce bizim kodumuzun yaptığı çağrılar:

- **`fsync` tam 2.000:** Her `Kaydet` iki kez `fsync` yapıyor, biri `metin.dat` biri `vektor.dat` için. 1.000 × 2 = 2.000.
- **`write` yaklaşık 7.000:** 2.000 tanesi bu iki dosyaya yazma. Kalan 5.000 kadarı ağa yazma, yani gRPC trafiği.
- **`pread64` yaklaşık 8.000:** Bir metni okumak iki `pread64` ediyor, biri başlık biri metin için. Koordinatör her ADD'den sonra metni geri okuyup kontrol ediyor (1.3), bu 1.000 × 2 = 2.000 çağrı. Her aramada düğümden `k + 20 = 30` sonuç isteniyor, bu da 100 × 30 × 2 = 6.000 çağrı.
- **`mmap` çok az:** `vektor.dat` bir kez belleğe eşleniyor, aramalar dosyayı sistem çağrısı yapmadan okuyor. Bu yüzden 100 arama `vektor.dat` için hiç `read` yapmıyor.

Listenin başındaki çağrılar ise Go'nun çalışma ortamından geliyor. `futex` thread'leri uyutup uyandırıyor, `nanosleep` Go'nun arka plandaki kısa beklemeleri, `epoll_pwait` de ağdan veri gelmesini bekleme. `read` çağrıları da ağdan okuma. Yaklaşık yarısı (4.561) "şu an veri yok" (`EAGAIN`) hatasıyla dönüyor. Bu bir arıza değil, Go bağlantıları beklemesiz okuyor, veri yoksa `epoll` ile bekliyor.

Bizim çağrılarımızın sayısı üç tekrarda neredeyse aynı, çünkü yapılan iş aynı. `futex` ve `nanosleep` sayıları zamanlamaya bağlı olduğu için biraz oynuyor.

`strace` altında hız ortalama 472 ADD/sn ve 325 ASK/sn çıktı. `strace` her çağrıda programı durdurduğu için bu sayılar gerçek hızı göstermiyor.

### M4: `ASK 10` süresi, 1, 3 ve 5 düğümle (bonus, Deniz)

**Ortam:** Intel Core i5-12450H (8 çekirdek, 12 thread), 8 GB bellek, WD PC SN740 512 GB SSD, Windows 11 Home, Docker Desktop (Docker Engine 29.10.2). Bilgisayar prizdeydi.

**Komut:** (Git Bash)

```
export MSYS_NO_PATHCONV=1
docker run --rm -v "$(pwd -W):/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest run ./cmd/olcum-m4
```

Ölçüm programı `cmd/olcum-m4`. Her durum için yeni bir küme kuruyor: koordinatör ve düğümler tek konteynerin içinde ayrı process'ler, `DEPO=disk`, `sahte-embedder`, sıcak önbellek. Her tekrarda 100 `ASK 10` soruldu, süre bu 100 sorunun ortalaması.

`KOPYA=1` kullandık. Böylece kayıtlar düğümlere tam eşit bölünüyor ve 1 düğümlü küme de çalışıyor (`R=2` iki düğüm ister). Kayıtlar ADD ile değil, doğrudan düğümlerin dosyalarına ve `katalog.log` dosyasına yazıldı, çünkü ADD her kayıtta `fsync` bekliyor. Program, aynı veri kaç düğüme bölünürse bölünsün cevapların aynı çıktığını da denetliyor.

**Her düğümde eşit kayıt (200.000), toplam veri büyüyor:**

| Düğüm | Toplam kayıt | 3 tekrar | Ortalama | 1 düğüme göre |
|---|---|---|---|---|
| 1 | 200.000 | 45,0 / 44,5 / 44,4 ms | **44,6 ms** | 1,00 |
| 3 | 600.000 | 44,1 / 44,2 / 44,5 ms | **44,3 ms** | 0,99 |
| 5 | 1.000.000 | 52,5 / 52,2 / 52,7 ms | **52,5 ms** | 1,18 |

**Aynı veri (600.000 kayıt), düğümlere eşit bölünmüş:**

| Düğüm | Düğüm başına kayıt | 3 tekrar | Ortalama | 1 düğüme göre |
|---|---|---|---|---|
| 1 | 600.000 | 134,1 / 133,8 / 134,7 ms | **134,2 ms** | 1,00 |
| 3 | 200.000 | 44,1 / 44,2 / 44,5 ms | **44,3 ms** | 0,33 |
| 5 | 120.000 | 33,9 / 34,3 / 32,1 ms | **33,4 ms** | 0,25 |

**Yorum:** Scatter-gather 3 düğümde beklentiyi tam karşıladı, 5 düğümde büyük ölçüde karşıladı.

- **Beklenti:** Koordinatör soruyu bütün düğümlere aynı anda gönderiyor. Bu yüzden süreyi toplam kayıt sayısı değil, en yavaş düğümün kendi kayıtlarını tarama süresi belirlemeli.
- **3 düğüm:** Veri 3 katına çıktığı hâlde süre aynı kaldı (44,6 ve 44,3 ms). Aynı veri 3 düğüme bölününce süre üçte bire indi.
- **5 düğüm:** Veri 5 katına çıkınca süre %18 uzadı. Aynı veri 5 düğüme bölününce 5 kat değil, 4 kat hızlandı. Büyük olasılıkla bunun nedeni düğümlerin aynı bilgisayarın işlemcisini ve belleğini paylaşması. Bu işlemcide 4 hızlı, 4 yavaş çekirdek var. 5 düğüm hızlı çekirdeklere sığmıyor, `ASK` da en yavaş düğümü bekliyor. Bunu ayrıca ölçmedik.

**Ölçümün sınırları:** Bütün düğümler tek bilgisayarda olduğu için sonuçlarda ağ gecikmesi yok. Düğümler ayrı bilgisayarlarda olsaydı işlemciyi paylaşmazlardı, ama her soruya ağda geçen süre eklenirdi.

### M5(a): `writev`, `fdatasync` ve `fallocate` ile kayıt hızı (bonus, Kubra)

**Ortam:** Intel Core i5-10210U, KIOXIA EXCERIA SATA SSD, Windows 11 Pro, Docker Desktop 4.103.0 (WSL 2, 11,58 GB bellek)

**Komut:** (Git Bash)

```
export MSYS_NO_PATHCONV=1
docker run --rm -v "$(pwd -W):/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test -run xxx -bench M5a -benchtime 1000x -count 10 -timeout 20m ./dugum/
```

Ölçüm kodu `dugum/m5a_linux_test.go` dosyasında, `disk.go` değiştirilmedi. Her denemede geçici bir dosyaya `metin.dat` biçiminde 1.000 kayıt (kayıt başına 86 bayt) yazıldı, her kayıttan sonra diske inmesi beklendi. Her yöntem 10 kez denendi. M2'de `Kaydet` iki dosyaya yazıyor, burada tek dosya var.

Bazı denemeler nedensiz görünen bir yavaşlamaya denk geldi (kayıt başına yaklaşık 3,3 ms yerine 6-10 ms). Hiçbir denemeyi atmadık. Ortalama bu denemelerden çok etkilendiği için ortancayı da yazdık ve yöntemleri ortancaya göre karşılaştırdık. 2 Ocak'ta düz `fsync` satırını yeniden ölçünce kayıt başına yaklaşık 9,5 ms çıktı (bkz. M2'deki tekrar). Bu yüzden aşağıdaki sayıların kendisine değil, aynı gün ölçülen yöntemlerin birbirine oranına bakılmalı.

**1. Başlık ve metin: iki `write`, tek `writev`, tek `write`** (kayıt/sn)

| Yöntem | `fsync` ile ortalama | `fsync` ile ortanca | En düşük – en yüksek | `fsync`'siz ortalama | `fsync`'siz ortanca |
|---|---|---|---|---|---|
| İki `write` | 263 | **295** | 108 – 317 | 352.175 | **367.720** |
| Tek `writev` | 277 | **292** | 117 – 316 | 667.080 | **684.489** |
| Tek `write` (`disk.go`'nun yaptığı) | 308 | **311** | 292 – 315 | 781.133 | **770.507** |

**Yorum:** `fsync` varken üç yöntem arasında anlamlı bir fark yok, ortancalar birbirine %7'den yakın. `fsync` yokken ise `writev`, iki `write`'tan yaklaşık 1,9 kat hızlı. Çünkü iki `write` çekirdeğe iki kez girip çıkıyor, `writev` bir kez. Kazanç kayıt başına yaklaşık 1,3 mikrosaniye. Bir `fsync`'li kayıt ise yaklaşık 3.300 mikrosaniye sürüyor, yani bu kazanç toplam sürenin on binde dördü kadar ve ölçümün oynamasının içinde kayboluyor.

`disk.go` başlığı ve metni bellekte tek dilimde birleştirip tek `write` ile yazıyor. Bu da tek sistem çağrısı olduğu için `writev`'e geçmenin bir kazancı olmaz.

**2. `fsync` ve `fdatasync`, yer önceden ayrılarak ve ayrılmadan** (kayıt/sn, hepsi tek `write` ile)

| Dosya | Bekleme | Ortalama | Ortanca | En düşük – en yüksek |
|---|---|---|---|---|
| Her kayıtta büyüyor | `fsync` | 311 | **313** | 289 – 317 |
| Her kayıtta büyüyor | `fdatasync` | 258 | **294** | 103 – 320 |
| `fallocate` ile önceden büyütülmüş | `fsync` | 589 | **601** | 490 – 617 |
| `fallocate` ile önceden büyütülmüş | `fdatasync` | 745 | **745** | 732 – 758 |
| Önceden sıfır yazılarak doldurulmuş | `fdatasync` | 764 | **757** | 741 – 798 |

**Yorum:**

- **Dosya büyürken `fdatasync` hızlandırmıyor.** `fdatasync`, veriyi okumak için gerekmeyen bilgileri (örneğin değiştirilme zamanı) diske yazmayı atlar. Ama sona ekleme her kayıtta dosyanın boyunu değiştiriyor. Yeni boy bilinmeden kayıt okunamayacağı için `fdatasync` da onu yazmak zorunda, yani `fsync` ile aynı işi yapıyor.
- **Yer önceden ayrılınca `fdatasync` yaklaşık 2,4 kat hızlanıyor (313 → 745).** Boy artık değişmiyor, bu yüzden çoğu kayıtta yalnızca verinin kendisi diske iniyor.
- **Aynı dosyada `fsync` de hızlanıyor ama daha az (601).** Boy değişmese de değiştirilme zamanı değişiyor ve `fsync` onu da yazıyor.
- **Sıfırla doldurmak, `fallocate`'e göre belirgin bir şey kazandırmıyor (757 ve 745).** `fallocate`'in ayırdığı bloklar "henüz yazılmadı" diye işaretlidir ve ilk yazmada bu işaretin de değişmesi gerekir. Ama 4 KB'lık bir bloğa yaklaşık 47 kayıt sığdığı için bu, 1.000 kayıtta en çok 20 kadar kez oluyor.

Bu nedenler `fsync`, `fdatasync` ve `fallocate`'in bilinen davranışına dayanıyor. Dosya sisteminin kaç kez ek bilgi yazdığını ayrıca saymadık.

**Sonuç:** Kayıt hızını belirleyen, sistem çağrısı sayısı değil diske inmesi beklenen iş. `metin.dat` için kazandıracak değişiklik `writev` değil, `fallocate` ile `fdatasync`'i birlikte kullanmak olurdu. Bunu asıl koda eklemedik, çünkü `disk.go` dosyayı sona ekleyerek yazıyor. Önceden büyütülmüş dosyada son kaydın nerede bittiğini dosya boyu söylemez, yazma yerini bizim tutmamız gerekirdi.

### M5(b): `mmap` aramasında `madvise` ipuçları (bonus, Çiğdem)

`madvise`, çekirdeğe eşlenmiş belleği nasıl kullanacağımızı önceden söylüyor. `MADV_SEQUENTIAL` "baştan sona sırayla okuyacağım", `MADV_WILLNEED` "hepsine yakında ihtiyacım var, okumaya şimdiden başla" demek. Aramanın sonucunu değiştirmiyor, yalnızca hızı etkileyebiliyor.

**Ortam:** M1'deki bilgisayar ve aynı 1.000.000 kayıt. Kod: `dugum/m5_test.go`

**Komut:**

```
docker run --rm -v "$PWD:/kod" -v vektor-go:/go/pkg/mod -v vektor-m1:/m1 -e M1_KLASOR=/m1/dugum-1 -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test -run xxx -bench M5b -benchtime 5x -count 3 ./dugum/
```

En yakın 10 kayıt arandı. Her satır 3 tekrarın ortalaması, her tekrarda 5 arama var. `madvise` çağrısı süreye dahil. Son üç sütun arama başına ortalama:

| Önbellek | İpucu | Süre (3 tekrar) | Ortalama | Minor fault | Major fault | Diskten okunan |
|---|---|---|---|---|---|---|
| Sıcak | yok | 442,4 / 434,0 / 433,9 ms | **437 ms** | 761 | 0 | 0 |
| Sıcak | `MADV_SEQUENTIAL` | 435,3 / 432,4 / 434,3 ms | **434 ms** | 752 | 0 | 0 |
| Sıcak | `MADV_WILLNEED` | 432,1 / 432,2 / 432,3 ms | **432 ms** | 752 | 0 | 0 |
| Soğuk | yok | 453,2 / 451,1 / 459,4 ms | **455 ms** | 1.143 | 0,9 | 1.544 MB |
| Soğuk | `MADV_SEQUENTIAL` | 459,6 / 458,5 / 454,1 ms | **457 ms** | 1.143 | 0,9 | 1.544 MB |
| Soğuk | `MADV_WILLNEED` | 461,8 / 454,8 / 452,8 ms | **456 ms** | 1.205 | 0,9 | 1.544 MB |

**Yorum:** İpuçları aramayı ölçülebilir biçimde hızlandırmadı. Ortalamalar arasındaki fark en çok 5 ms (yaklaşık %1), aynı ayarın tekrarları arasındaki oynama ise 9 ms'ye kadar çıkıyor.

- **Sıcak önbellekte** dosyanın tamamı zaten bellekte, diskten okunan veri 0. İki ipucu da diskten okumayla ilgili olduğu için kazandıracakları bir şey yok.
- **Soğuk önbellekte** 1,5 GB'ın tamamı diskten okunuyor, ama arama başına yalnızca 1 kadar major fault var. Vektörlere baştan sona sırayla bakıyoruz. Çekirdek bunu kendisi fark edip sıradaki sayfaları biz istemeden okuyor (readahead). İpuçları, zaten yapılan bir işi istemiş oluyor.
- Soğuk arama sıcaktan yalnızca 18 ms uzun. Yani sürenin çoğu diski beklemekle değil, 1.000.000 iç çarpımı hesaplamakla geçiyor. Okuma daha erken başlasa bile kazanılacak süre az.

Sonuç olarak `arama.go` içine `madvise` eklemedik. Sıra atlayarak okuyan bir arama ya da daha yavaş bir disk olsaydı sonuç farklı çıkabilirdi.

**Ölçümün sınırları:** M1'deki gibi "soğuk", dosyanın Docker içindeki Linux'un önbelleğinden atılması demek, macOS'un kendi önbelleği boşaltılmadı. Bir ipucu sonraki ölçümü etkilemesin diye eşleme her aramadan önce yeniden açılıyor. Sıcak `mmap` için minor fault sayısının M1'dekinden (32) yüksek olmasının nedeni bu. Ölçüm sırasında bilgisayar pildeydi.

## 4. Test sonuçları

### Diske yazma ve kurtarma testleri (Kubra)

M2'deki bilgisayarda 13 testin 13'ü geçti. Önemli olanlar:

| Test | Neyi deniyor |
|---|---|
| `TestDosyaBicimi` | Diskteki baytlar ödevdeki biçimle aynı mı |
| `TestIdempotent` | Aynı id ikinci kez gelince tekrar yazılmıyor mu |
| `TestEszamanli` | 8 goroutine aynı id'leri aynı anda yazınca her biri bir kez mi kaydediliyor |
| `TestYarimKayitHerBaytta` | Yazma farklı noktalarda yarıda kesilince dosyalar düzgün kurtarılıyor mu |
| `TestSonVektorSifirKalirsa` | Son vektör sıfır kalmışsa yalnızca o kayıt mı siliniyor, ortadaki sıfırsa düğüm hata veriyor mu |
| `TestOrtadaBozulmaSilinmez` | Dosyanın ortası bozuksa düğüm hiçbir şey silmeden hata veriyor mu |
| `TestKill9` | Program yazarken 10 kez `kill -9` ile öldürülünce `OK` alan kayıtlar duruyor mu |

`TestKill9` sırasında `OK` almış 50 kaydın hepsi sonradan okunabildi.

### Bir `Kaydet` sırasındaki sistem çağrıları

M2'deki bilgisayarda, tek kayıt ekleyen `TestDosyaBicimi` testi `strace` altında çalıştırıldı. Komut (Git Bash):

```
export MSYS_NO_PATHCONV=1
docker run --rm --cap-add SYS_PTRACE -v "$(pwd -W):/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint sh ghcr.io/omu-ceng-research/sysprog-go:latest -c 'go test -c -o /tmp/t ./dugum && strace -f -y -e trace=write,fsync /tmp/t -test.run TestDosyaBicimi 2>&1 | grep "\.dat"'
```

Çıktı (yalnızca geçici klasörün yolu `...` ile kısaltıldı):

```
[pid  5162] fsync(5<.../metin.dat>) = 0
[pid  5162] fsync(8<.../vektor.dat>) = 0
[pid  5162] write(5<.../metin.dat>, "\2\1\0\0\0\0\0\0\t\0\0\0&9\364\313123456789", 25) = 25
[pid  5162] fsync(5<.../metin.dat>) = 0
[pid  5162] write(8<.../vektor.dat>, "\2\1\0\0\0\0\0\0\5\1\2<\5\1\2<\5\1\2<\5\1\2<\5\1\2<\5\1\2<"..., 1544) = 1544
[pid  5162] fsync(8<.../vektor.dat>) = 0
```

- **İlk iki satır** `Kaydet` değil, açılıştaki kurtarma: iki dosya da `fsync` ediliyor (1.1).
- **Sonraki dört satır** tek bir `Kaydet`: metni yaz, `fsync`, vektörü yaz, `fsync`. Onay ancak son `fsync` döndükten sonra veriliyor.
- **25 baytın** 16'sı başlık (id 8, uzunluk 4, CRC32 4), 9'u metin (`123456789`). **1544 baytın** 8'i id, 1536'sı vektör.

### T1–T5

| Test | Durum |
|---|---|
| T1 | **Geçti.** 10.000 ADD'nin hepsi `OK`, düğüm başına 3.889 ile 4.137 kayıt (sınır 3.200 ile 4.800) |
| T2 | **Geçti.** Bir düğüm ölüyken 10.000 GET doğru, 20 sorunun `ASK 10` sonuçları aynı |
| T3 | **Geçti.** Yük altında bir düğüm öldürülüp yeniden başlatıldı, `OK` almış 10.615 kaydın hepsi okundu |
| T4 | **Geçti.** Koordinatör öldürülüp yeniden başlatıldı, 5.819 kaydın hepsi okundu, yeni ADD'ler çalıştı |
| T5 | **Geçti.** 1.000.000 kayıtta `ASK 10` ortalama 0,44 sn, en çok 0,57 sn (sınır 2 sn) |

**T1 ayrıntısı:** `R=2`, 5 düğüm, diske yazma (`-depo disk`), `sahte-embedder` ve `YERLESIM=shard` ile yapıldı. Windows'ta Docker Desktop kullanıldı. Koordinatör ve düğümler tek konteynerin içinde ayrı process'ler olarak çalıştı (`scripts/yerel-kume.sh`). Komut (PowerShell):

```
docker run --rm -v "${PWD}:/kod:ro" -v vektor-go:/go/pkg/mod --entrypoint bash ghcr.io/omu-ceng-research/sysprog-go:latest -c 'cp -r /kod /tmp/k && cd /tmp/k && export YERLESIM=shard && bash scripts/yerel-kume.sh 5 disk && bin/yuk ekle -n 10000 -es 8 && sleep 4 && bash scripts/sor.sh STATS'
```

10.000 ADD 17,83 saniye sürdü. Yükleme sonrası `STATS` çıktısı:

```
DUGUM 1 127.0.0.1:7101 CANLI 3995
DUGUM 2 127.0.0.1:7102 CANLI 4019
DUGUM 3 127.0.0.1:7103 CANLI 3889
DUGUM 4 127.0.0.1:7104 CANLI 3960
DUGUM 5 127.0.0.1:7105 CANLI 4137
TOPLAM 10000
```

Dağılım hesabı: her kayıt 2 kopya olduğu için toplam 20.000 kopya var, düğüm başına ortalama 10.000 × 2 / 5 = 4.000. İzin verilen aralık 4.000 × 0,8 = 3.200 ile 4.000 × 1,2 = 4.800 arası.

| Düğüm | Kayıt | Ortalamadan fark |
|---|---|---|
| 1 | 3.995 | %-0,1 |
| 2 | 4.019 | %+0,5 |
| 3 | 3.889 | %-2,8 |
| 4 | 3.960 | %-1,0 |
| 5 | 4.137 | %+3,4 |

En büyük fark %3,4, izin verilen %20. `TOPLAM` satırı kopyaları ayrı saymadığı için 10.000 yazıyor.

**T2, T3 ve T4 ayrıntısı (Duru):** M3'teki bilgisayarda yapıldı. Küme 5 düğüm, `R=2`, `DEPO=disk`, `YERLESIM=shard` ve `sahte-embedder` ile, her düğüm ayrı konteynerde çalıştı. Komut:

```
bash scripts/cokme-testi.sh
```

Script kendi kümesini açıyor, üç senaryoyu sırayla çalıştırıyor ve bitince kümeyi siliyor. Asıl kümenin kayıtlarına dokunmuyor. Çıktısı:

```
Çökme testi (docker): 5 düğüm, R=2, disk, sahte-embedder
  12:51:35 küme açılıyor (ilk seferde birkaç dakika sürebilir)
  12:51:42 T2: 10000 kayıt ekleniyor
           DUGUM 1 172.18.0.3:7100 CANLI 4053
           DUGUM 2 172.18.0.4:7100 CANLI 3965
           DUGUM 3 172.18.0.5:7100 CANLI 3843
           DUGUM 4 172.18.0.6:7100 CANLI 4017
           DUGUM 5 172.18.0.7:7100 CANLI 4122
           TOPLAM 10000
  12:51:52 T2: dugum-5 kill -9 ile öldürülüyor
  12:51:54 T2: 10000 kayıt okunuyor
  12:51:59 T3: ADD yükü başlıyor
  12:51:59 T3: yük sürerken dugum-1 kill -9 ile öldürülüyor
  12:52:06 T3: dugum-1 yeniden başlatılıyor (yük sürüyor)
  12:52:07 T3: 10615 ADD OK aldı, 0 ADD hata aldı; OK alanlar okunuyor
  12:52:08 T3: geri dönen düğümün kopyaları için dugum-2 öldürülüp yeniden okunuyor
  12:52:15 T4: 5000 kayıt ekleniyor
  12:52:19 T4: yük sürerken koordinatör kill -9 ile öldürülüyor
  12:52:22 T4: koordinatör döndü; 5000 + 819 kayıt okunuyor

T2 (1 düğüm kill -9, 10000 GET + 20 ASK):  GECTI
T3 (yük altında kill -9 ve yeniden başlatma):  GECTI
T4 (koordinatör kill -9, 5000 kayıt + yeni ADD):  GECTI
```

- **T2:** Aynı 20 soru üç kez soruldu: düğüm ölmeden önce, öldükten hemen sonra ve düğüm `OLU` sayıldıktan sonra. Sonuçlar üçünde de aynı çıktı.
- **T3:** Düğüm geri döndükten sonra başka bir düğüm de öldürülüp bütün kayıtlar yeniden okundu. Böylece geri dönen düğümdeki kopyalar da denenmiş oldu.
- **T4:** 5.000 kayıttan sonra koordinatör, yeni kayıtlar eklenirken öldürüldü. O sırada `OK` almış 819 kayıt da okundu. Ardından 500 yeni ADD'nin hepsi `OK` aldı.

İlk denemede T2 kalmıştı. Bir düğüm koordinatörden önce açılıp adresini `127.0.0.1` olarak bildirmişti ve cevaplar `5/5` yerine `4/5` geliyordu. Script artık önce koordinatörün açılmasını bekliyor. Yukarıdaki sonuçlar bu düzeltmeden sonra alındı.

**T2, T3 ve T4 tekrarı (Kubra, 2 Ocak 2027):** `kurtar`'a son vektör kontrolü eklendikten sonra (bkz. 1.1) aynı script M2'deki Windows bilgisayarda yeniden çalıştırıldı. Bu, tek bilgisayarda 5 ayrı konteynerle yapılan testtir:

```
  19:01:21 T2: 10000 kayıt ekleniyor
  19:02:51 T2: dugum-3 kill -9 ile öldürülüyor
  19:02:55 T2: 10000 kayıt okunuyor
  19:03:04 T3: ADD yükü başlıyor
  19:03:10 T3: yük sürerken dugum-3 kill -9 ile öldürülüyor
  19:03:16 T3: dugum-3 yeniden başlatılıyor (yük sürüyor)
  19:03:25 T3: 2307 ADD OK aldı, 0 ADD hata aldı; OK alanlar okunuyor
  19:03:27 T3: geri dönen düğümün kopyaları için dugum-4 öldürülüp yeniden okunuyor
  19:03:37 T4: 5000 kayıt ekleniyor
  19:04:21 T4: yük sürerken koordinatör kill -9 ile öldürülüyor
  19:04:25 T4: koordinatör döndü; 5000 + 366 kayıt okunuyor

T2 (1 düğüm kill -9, 10000 GET + 20 ASK):  GECTI
T3 (yük altında kill -9 ve yeniden başlatma):  GECTI
T4 (koordinatör kill -9, 5000 kayıt + yeni ADD):  GECTI
```

**T3 ön denemesi (düğüm tarafı):** Ayrı bir Linux ortamında 3 düğümlü küme, tek kopya (`YERLESIM=basit`) ile çalıştırıldı. Kayıt eklenirken bir düğüm `kill -9` ile öldürülüp yeniden başlatıldı. `OK` almış 8.231 kaydın hepsi okunabildi. `R=2` ile yapılan asıl T3 yukarıda.

**T5 ayrıntısı:** M1'deki bilgisayarda ve aynı 1.000.000 kayıtla, 1 koordinatör ve 1 düğüm (`-depo disk`) çalıştırıldı, `sahte-embedder` kullanıldı. `yuk sor -n 20 -k 10` komutu 3 kez çalıştırıldı, ortalamalar 450, 436 ve 435 ms çıktı. Kayıtlar `cmd/toplu-yukle` ile doğrudan düğümün dosyalarına yazıldığı için koordinatörün katalogunda yoklar. Bu yüzden bu test süreyi ölçüyor, sonuçların doğruluğunu ise `TestAraBellekDepoIleAyni` denetliyor.

### Farklı bilgisayarlarda T1 ve T2 denemelerimiz

T1 ve T2'yi kendi bilgisayarlarımızda, aynı ağ üzerinden iki kez denedik:

| | 1. deneme | 2. deneme |
|---|---|---|
| Tarih | 25 Aralık 2026 | 2 Ocak 2027 |
| Bilgisayar | 4 (2 Mac, 2 Windows) | 3 (1 Mac, 2 Windows) |
| Kod | Skor düzeltmesinden önce | Skor düzeltmesinden sonra |
| T1 | **Geçti** | **Geçti** |
| T2 | **Tam geçmedi:** kayıt kaybı yok, 20 sorunun 2'sinde sonuç değişti | **Geçti:** 20 sorunun sonuçları aynı |

İkinci denemeye Duru'nun Mac'i katılamadı, bu yüzden düzeltilmiş kod 4 bilgisayarla henüz denenmedi. Sorun Mac ile Windows arasındaki farktan çıktığı için ikinci denemede de iki tür bilgisayar birlikte kullanıldı.

İki denemede de küme `scripts/kume-makinesi.sh` ile açıldı ve ayarlar aynıydı: 5 düğüm, `R=2`, `DEPO=disk`, `YERLESIM=shard`, `sahte-embedder`.

```bash
export EMBEDDER=sahte-embedder
bash scripts/kume-makinesi.sh koordinator yok                          # koordinatör
IP=<kendi-IP> bash scripts/kume-makinesi.sh dugum <koordinator-IP> 1   # her düğüm ayrı terminalde
```

#### 1. deneme: 4 bilgisayar (25 Aralık 2026)

| Bilgisayar | Çalışan |
|---|---|
| Çiğdem (Mac) | Koordinatör, düğüm 1841 ve 1842 |
| Kubra (Windows) | Düğüm 1391 |
| Deniz (Windows) | Düğüm 1831 |
| Duru (Mac) | Düğüm 1821 |

**T1 geçti.** 10.000 ADD'nin hepsi `OK` aldı. `STATS` çıktısı:

```
DUGUM 1391 10.142.2.139:7101 CANLI 4013
DUGUM 1821 10.142.2.182:7101 CANLI 4267
DUGUM 1831 10.142.2.183:7101 CANLI 4021
DUGUM 1841 10.142.2.184:7101 CANLI 3790
DUGUM 1842 10.142.2.184:7102 CANLI 3909
TOPLAM 10000
```

Ortalama 4.000, en büyük fark %6,7 (düğüm 1821), izin verilen %20.

**T2 tam geçmedi.** 20 soru soruldu, Deniz'in düğümü (1831) `docker kill -s KILL` ile öldürüldü, aynı sorular yeniden soruldu. 10.000 GET'in hepsi doğruydu, ama iki sorunun `ASK 10` sonucu değişti. `diff` çıktısı:

```
85d84
< soru 9: 4868 0.5705 Kayıt 4868: Muhafız handa kılıç onardı.
86a86
> soru 9: 4868 0.5705 Kayıt 4868: Muhafız handa kılıç onardı.
190c190
< soru 19: 5468 0.5121 Kayıt 5468: Muhafız handa mektup çaldı.
---
> soru 19: 5268 0.5121 Kayıt 5268: Muhafız handa harita çaldı.
```

9. soruda aynı kayıtlar geldi, biri bir sıra aşağı indi. 19. soruda 5468 yerine, yazılan skoru aynı olan 5268 geldi.

Bu denemede T3 ve T4'ü de ek olarak çalıştırdık, ikisi de geçti:

**T3:** Kayıt eklenirken düğüm 1831 öldürülüp yeniden başlatıldı, `OK` almış 25.603 kayıt okundu. Düğüm geri döndükten sonraki ilk okumada 8 kayıt `ERISILEMEZ` hatası verdi. Ardından düğüm 1391 ölüyken ve o da geri döndükten sonra bütün kayıtlar yeniden okundu, ikisinde de hata çıkmadı ve bu 8 kayıt da okundu. Kayıtlar kaybolmadığı için nedenin kablosuz ağdaki kısa bir takılma olduğunu düşünüyoruz, ama bunu ayrıca doğrulamadık.

**T4:** Kayıt eklenirken koordinatör öldürüldü. Yeniden açılınca katalogu diskten yükledi, `TOPLAM` 42.574 çıktı: önceki 35.603 kayıt, T4'ün 5.000 kaydı ve koordinatör ölmeden önce `OK` almış 1.971 kayıt. Hepsi okundu, ardından eklenen 500 yeni kaydın hepsi de `OK` aldı.

#### Hatanın nedeni ve düzeltme (28 Aralık 2026)

Aynı kaydın skoru Mac'te ve Windows'ta son basamaklarda farklı çıkabiliyordu. Skoru hesaplayan hazır `vektor.IcCarpim` fonksiyonunda şu satır var:

```go
t += a[i] * b[i]
```

Go bunu Apple M işlemcide çarpma ve toplamayı birlikte yapan tek bir komuta (FMA) çeviriyor ve sonucu bir kez yuvarlıyor. Intel/AMD işlemcide ise çarpım ve toplam ayrı ayrı yuvarlanıyor. Deniz'in Windows'u kapanınca bazı kayıtların skoru Mac'teki kopyadan geldi. Skoru neredeyse eşit olan kayıtlar da bu küçük fark yüzünden yer değiştirdi. Tek bilgisayardaki T2'de bütün düğümler aynı işlemcide çalıştığı için bunu daha önce görmemiştik.

`dugum/arama.go` artık skoru kendi `icCarpim` fonksiyonuyla hesaplıyor:

```go
t += float32(a[i] * b[i])
```

Buradaki `float32(...)` çevrimi Go'nun iki işlemi birleştirmesini engelliyor, böylece iki işlemci de aynı sonucu buluyor (bkz. 1.2). Hazır `vektor/vektor.go` dosyasını değiştirmedik. Bunu `TestIcCarpimHerIslemcideAyni` testi denetliyor.

#### 2. deneme: 3 bilgisayar (2 Ocak 2027)

Düzeltilmiş kodu, bir telefonun paylaştığı ağa bağlı 3 bilgisayarda çalıştırdık:

| Bilgisayar | Çalışan |
|---|---|
| Çiğdem (Mac) | Koordinatör, düğüm 601 ve 602 |
| Kubra (Windows) | Düğüm 1031 ve 1032 |
| Deniz (Windows) | Düğüm 411 |

**T1 geçti.** Kümede önceden 10.000 kayıt vardı. 5 düğüm de `CANLI` iken 10.000 kayıt daha eklendi (id 10001–20000), hepsi `OK` aldı. Tablo, bu eklemede her düğümün kayıt sayısının ne kadar arttığını gösteriyor (sınır 3.200 ile 4.800):

| Düğüm | Eklenen kayıt | 4.000'den fark |
|---|---|---|
| 411 | 4.085 | %+2,1 |
| 601 | 4.012 | %+0,3 |
| 602 | 3.990 | %-0,3 |
| 1031 | 3.942 | %-1,5 |
| 1032 | 3.971 | %-0,7 |

**T2 geçti.** 20 soru soruldu (hepsine `5/5` cevap geldi), sonra Kubra'nın düğümü `docker kill -s KILL dugum-1031` ile öldürüldü ve aynı sorular yeniden soruldu. `T`, koordinatörün içindeki `cokme-testi.sh` için kısayol:

```
T _sor > ~/Desktop/son-test/sonra.txt
diff <(grep -v RESULTS ~/Desktop/son-test/once.txt) <(grep -v RESULTS ~/Desktop/son-test/sonra.txt) && echo "ASK AYNI"
T _oku t1 | grep -c .
T _oku t1b | grep -c .
T _stats

ASK AYNI
0
0
DUGUM 411 10.242.205.41:7101 CANLI 4085
DUGUM 601 10.242.205.60:7101 CANLI 8996
DUGUM 602 10.242.205.60:7102 CANLI 9065
DUGUM 1031 10.242.205.103:7101 OLU 8770
DUGUM 1032 10.242.205.103:7102 CANLI 9084
TOPLAM 20000
```

- **`ASK AYNI`:** 20 sorunun 200 sonuç satırının hepsi düğüm ölmeden öncekiyle aynı. İkinci sorguda cevaplar kalan 4 düğümün hepsinden geldi (`4/4`).
- **İki `0`:** `_oku` yalnızca yanlış okunan kayıtları yazıyor. 20.000 GET'in hepsi doğru.
- Ardından düğüm 1031 yeniden başlatıldı ve 8.770 kaydıyla kümeye döndü.

### Gerçek modelle soru testi

T1–T5 `sahte-embedder` ile yapıldı. Bu testte ise gerçek embedding modeliyle (`model-embedder`) aramanın doğru cümleyi bulup bulmadığına bakıldı. Test, dört görevin hepsi tamamlanıp `main` dalında birleştirildikten sonra yapıldı.

**Ortam:** Intel Core i5-10210U, 24 GB bellek, Windows 11 Pro, Docker Desktop 4.103.0. Küme tek bilgisayarda, 5 düğüm, `R=2`, `DEPO=disk` ve `YERLESIM=shard` ile çalıştı.

```bash
docker compose build
docker compose up -d koordinator   # önce koordinatörün açılması beklenir
docker compose up -d
docker compose exec koordinator bash /kod/scripts/yukle.sh /kod/veri/ornek-masal.txt
docker compose exec koordinator yuk soru-testi /kod/veri/ornek-sorular.txt
```

**Sonuç: 21 / 25.** Örnek masalın 50 cümlesi hatasız yüklendi. 21 soruda doğru cümle ilk 5 sonuç içinde geldi, bunların 18'inde 1. sıradaydı. Hazır `BellekDepo` için verilen sonuç da 21 / 25.

İlk 5 sonuçta bulunamayan sorular:

- Dağda yol gösteren hayvan hangisiydi?
- Yaşlı kadın kahramana hangi armağanı verdi?
- Edric Holt hangi silahı kullandı?
- Dönüşü kutlamak için ne yakıldı?

Bu dört soru, `ornek-sorular.txt` dosyasında embedding'in zorlandığı sorular olarak ayrılmış. Masaldan çok farklı kelimelerle soruldukları için `BellekDepo` ile de bulunamadıkları orada yazıyor.

Bu test yalnızca `ASK` komutunu ölçüyor. `ANSWER` denemesi bir sonraki bölümde.

### Dil modeliyle soru sorma: 4 bilgisayar (25 Aralık 2026)

25 Aralık'taki 4 bilgisayarlı küme kapatılmadan `ASK` ve `ANSWER` komutları denendi. Amaç, bir üyenin kendi düğümünde bulunmayan bir cümle hakkında soru sorup cevap alabildiğini görmekti. Koordinatör `model-embedder` ile yeniden başlatıldı, dil modeli (Qwen3.5-0.8B, `kucuk`) Kubra'nın bilgisayarında çalıştı.

```bash
bash scripts/dil-modeli.sh kucuk                           # Kubra
export EMBEDDER=model-embedder                             # Çiğdem
bash scripts/kume-makinesi.sh koordinator 10.142.2.139     # Çiğdem
docker exec <koordinatör> bash /kod/scripts/yukle.sh /kod/veri/ornek-masal.txt 5000001
```

Örnek masalın 50 cümlesi hatasız yüklendi (`OK: 50   ERROR: 0`, 6,15 sn). Sorular koordinatörün 7000 portuna bağlanılarak elle yazıldı:

```bash
nc 10.142.2.184 7000                                             # Mac
( exec 3<>/dev/tcp/10.142.2.184/7000; cat <&3 & cat >&3 )        # Windows, Git Bash
```

Cümlenin düğümde olmadığı, düğümün veri dosyasında cevaptaki kelime aranarak kontrol edildi (0 çıkması, cümlenin o düğümde olmadığını gösterir):

```bash
docker exec dugum-1831 grep -a -c Merdiven /veri/dugum-1831/metin.dat
```

**`ASK` ile sorulanlar** (Kubra'nın sorularına 5 düğüm cevap verdi. Diğerlerinde Duru'nun düğümü kapalıydı, 4 düğüm cevap verdi):

| Soran | Soru | İlk sıradaki cümle | Skor | Kendi düğümünde arama |
|---|---|---|---|---|
| Deniz | Kara kuzgunun gösterdiği geçidin adı neydi? | Kara kuzgunun gösterdiği geçidin adı Taş Merdiven idi. | 0,8641 | `Merdiven`: 0 |
| Duru | Bu hikâyeyi ilk kez kim anlattı? | Bu hikâyeyi ilk kez Emmet adlı gezgin bir şarkıcı anlattı. | 0,8868 | düğümü kapalıydı |
| Çiğdem | Leydi Liane oğluna uğur getirsin diye ne taktı? | Annesi Leydi Liane oğluna uğur getirsin diye gümüş bir madalyon taktı. | 0,9310 | `madalyon`: 1841'de 0, 1842'nin sonucu kaydedilmedi |
| Kubra | Edric Holt'un atının adı neydi? | Edric Holt biraz düşündü ve “Gölge!” diye cevap verdi. (Doğru bilgi 2. sırada, 0,8602: Edric Holt Fırtına adlı atına binip beş yol arkadaşıyla yola çıktı.) | 0,8786 | `kahverengi`: 0 (Deniz'in düğümünde 1) |
| Kubra | Yolculuk kaç gün sürdü? | Yolculuk on dört gün sürdü. | 0,8838 | bakılmadı |

**`ANSWER 5` ile sorulanlar:**

| Soran | Soru | Gelen cevap |
|---|---|---|
| Çiğdem | Değerli eşyayı kim çaldı? | Draven taş kuleden kırk düğümlü beyaz kuşağı çalıp kaçtı. |
| Kubra | Edric Holt'un atının adı neydi? | Fırtına |
| Kubra | Bilmecenin doğru cevabı neydi? | Bilmecenin doğru cevabı gölge idi. |
| Kubra | Kestrin kasabasını kim yönetirdi? | Lord Alaric Kral Aldren'in en sadık adamlarından biriydi. |

Soru koordinatöre gidiyor, koordinatör bütün canlı düğümlerde arama yapıp en yakın cümleleri topluyor. `ANSWER` bu cümleleri dil modeline veriyor. Bu yüzden cümlenin soruyu soran kişinin bilgisayarında olması gerekmiyor. Kestrin sorusunda isim doğru geldi, ama cümle soruya tam cevap vermiyor.

### Arama testleri (Çiğdem)

6 testin 6'sı geçti:

| Test | Neyi deniyor |
|---|---|
| `TestAraBellekDepoIleAyni` | Sonuçlar hazır `BellekDepo` ile aynı mı (eşleme büyürken ve yeniden açılınca da). Skorda 1e-6'ya kadar fark kabul ediliyor, çünkü `BellekDepo` hazır `IcCarpim`'i kullanıyor |
| `TestAraSinirDurumlari` | Boş depo, `k` kayıt sayısından büyük, hatalı sorgu, kapalı depo |
| `TestAraEsitSkor` | Skorlar eşitse küçük id önce geliyor mu |
| `TestAraKaydetEszamanli` | Kayıt eklenirken 4 goroutine arama yapınca onaylanan kayıt bulunuyor mu |
| `TestAraSirasindaKapat` | Arama sürerken depo kapatılırsa program çöküyor mu |
| `TestIcCarpimHerIslemcideAyni` | Skor Mac'te de Windows'ta da bit bit aynı mı |

### Dağıtım ve sorgu testleri (Deniz)

T1'in yapıldığı bilgisayarda 13 testin 13'ü geçti. Testler aynı program içinde küçük bir küme açıyor, düğümün ölmesi ve donması taklit ediliyor. Komut (PowerShell):

```
docker run --rm -v "${PWD}:/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test -v ./koordinator/
```

Önemli olanlar:

| Test | Neyi deniyor |
|---|---|
| `TestDagilimHesabi` | 3 ile 9 arası düğümde dağılım ±%20 içinde mi (en büyük fark %4,9) |
| `TestHaritaAzDegisir` | Bir düğüm ölünce diğer düğümlerin sırası aynı kalıyor mu |
| `TestYedekDugum` | Yazamayan düğümün yerine yedek düğüm kullanılıyor mu |
| `TestYetersizKopya` | `R` onay yoksa hata dönüyor ve yarım kayıt gizli kalıyor mu |
| `TestEskiMetinOnaylanmaz` | Yarım kalmış ADD'den kalan eski metin kopya sayılmıyor mu |
| `TestDugumOlunceAyniCevap` | Bir düğüm ölünce GET ve ASK sonuçları aynı kalıyor mu |
| `TestDonmusDugum` | Cevap vermeyen düğüm GET ve ASK'ı zaman aşımından fazla bekletiyor mu |

### Katalog testleri (Duru)

T2–T4'ün yapıldığı bilgisayarda `koordinator` klasöründeki testlerin hepsi geçti (13 dağıtım ve sorgu, 8 katalog testi). Komut (Mac):

```
docker run --rm -v "$(pwd):/kod" -v vektor-go:/go/pkg/mod -w /kod --entrypoint go ghcr.io/omu-ceng-research/sysprog-go:latest test ./koordinator/
```

| Test | Neyi deniyor |
|---|---|
| `TestEszamanliAyniId` | 16 istemci aynı id'yi aynı anda ekleyince yalnızca biri mi `OK` alıyor |
| `TestKatalogBicimi` | Dosyadaki baytlar 1.4'teki biçimle aynı mı |
| `TestFsyncOKdenOnce` | `fsync` bitmeden kayıt görünmüyor ve GET beklemiyor mu |
| `TestFsyncHatasi` | `fsync` hata verirse `OK` dönmüyor ve yeni kayıt alınmıyor mu |
| `TestKatalogGeriGelir` | Koordinatör yeniden açılınca 1.000 kayıt geri geliyor mu |
| `TestYarimSonKayit` | Son kayıt farklı baytlarda yarıda kalınca yalnızca o mu kesiliyor |
| `TestBozukSonKayit` | Son kaydın bir baytı değişince CRC bunu yakalıyor mu |
| `TestOrtadaBozulmaSilinmez` | Dosyanın ortası bozuksa hiçbir şey silinmeden hata mı veriliyor |

## 5. İş bölümü
**Proje panosu:** [GitHub Projects](https://github.com/users/kubrakhsyn/projects/2)

| Üye | Sorumlu olduğu kısım | Test ve ölçüm |
|---|---|---|
| Kubra | `disk.go`: diske yazma ve kurtarma; `arama.go` içindeki skor düzeltmesi (`icCarpim`) | T3 (düğüm tarafı), M2, M5(a) |
| Çiğdem | `arama.go`: `mmap` ile arama | T5, M1, M5(b) |
| Deniz | `yerlesim.go`: dağıtım ve sorgu | T1, M4 |
| Duru | `yerlesim.go`: katalog; `cokme-testi.sh`; çok makineli kurulum | T2, T3 (bütün küme), T4, M3 |

---

> Buradan sonrası hocanın şablonundaki kullanım kılavuzudur, değiştirilmemiştir.

# Dağıtık Vektör Deposu — Şablon

Sistem Programlama 2026–2027 dönem ödevinin şablon reposudur. Ödevin bütün
ayrıntıları (mimari, görevler, testler, puanlama, takvim) ödev metninde
anlatılmaktadır. Bu dosyada yalnızca şablonun nasıl çalıştırıldığı yer almaktadır.

### 📄 [Ödev metni için tıklayınız](odev/ODEV-METNI.md)

- [Ödevin akışı: bir cümle sisteme nasıl girer, bir soru nasıl cevaplanır?](odev/ODEV-AKISI.md)
- [Uygulama: ödevdeki sistem çağrılarının C ve Go örnekleri](uygulama/README.md)

Şablon ilk günden uçtan uca çalışmaktadır: küme kurulmakta, masallar yüklenmekte,
sorular anlamca aranmakta ve dil modeli cevap üretmektedir. Ancak kayıtlar yalnızca
bellekte ve tek kopya tutulmaktadır; bir düğüm `kill -9` ile öldürüldüğünde kayıtlar
kaybolmaktadır. Bu eksikleri gidermek sizin görevinizdir.

## Repo nasıl kullanılmalıdır?

- Bu repo, grubun **yalnızca bir üyesi** tarafından fork'lanmalıdır (sağ üstteki
  **Fork** düğmesi). Diğer üyeler bu fork'a collaborator olarak eklenmeli
  (Settings → Collaborators) ve bütün grup aynı fork üzerinde çalışmalıdır.
- Biten ödev, fork'un `main` dalına **push** edilmeli ya da dallardan pull request
  açılarak fork'un içinde **merge** edilmelidir. Şablon repoya
  (`Omu-Ceng-Research/vektor-deposu`) pull request açılmamalıdır.
- Teslim, fork'un `main` dalına konan `v1.0` etiketiyle, en geç **3 Ocak 2027 Pazar 23.59**
  yapılmaktadır (ayrıntılar: [ödev metni, 11.1](odev/ODEV-METNI.md#111-teslim)).
- 3 ve 4 kişilik gruplar için önerilen iş bölümü ve haftalık plan
  [ödev metninin 10. bölümünde](odev/ODEV-METNI.md#10-çalışma-takvimi-ve-iş-bölümü) verilmektedir.

```bash
git clone https://github.com/<fork-sahibi>/vektor-deposu
cd vektor-deposu
# ... çalışma ...
git push origin main
git tag v1.0 && git push origin v1.0      # teslim
```

## İçindekiler

| Bileşen | Dosya | Durum |
|---|---|---|
| Küme üyeliği: katılım, kalp atışı, CANLI/OLU | `koordinator/kume.go`, `dugum/uyelik.go` | hazır |
| gRPC arayüzü ve üretilmiş kodu | `proto/kume.proto`, `kumepb/` | hazır |
| Düğümler arası mesaj (Selam) | `dugum/sunucu.go`, `dugum/uyelik.go` | hazır |
| İstemci protokolü (ADD, GET, ASK, ANSWER, STATS, QUIT) | `koordinator/protokol.go`, `koordinator/sunucu.go` | hazır |
| Embedding modeli (çocuk process, pipe) | `koordinator/embedder.go`, `cmd/sahte-embedder` | hazır |
| Dil modeli ile cevap üretme | `koordinator/uretici.go` | hazır |
| Tek komutla çalıştırma | `docker-compose.yml`, `Dockerfile`, `.env` | hazır |
| Ölçüm ve test araçları (`yuk`, `onbellek`, `strace-dugum.sh`) | `cmd/yuk`, `cmd/onbellek`, `scripts/strace-dugum.sh` | hazır |
| **Görev A:** sistem çağrılarıyla diske yazma | `dugum/disk.go` | **★ sizin** |
| **Görev B:** shard koordinasyonu, katalog | `koordinator/yerlesim.go` | **★ sizin** |
| Çökme testi scripti | `scripts/cokme-testi.sh` | **★ sizin** |
| Geçici yerine-koyucular | `dugum/bellek.go`, `koordinator/basit_yerlesim.go` | hazır, sonra kullanılmayacak |

## 1. Gereksinimler

- Docker Desktop (Windows, macOS) ya da Docker Engine (Linux)
- `go-baslangic` reposundaki ortam. İmajlar ilk çalıştırmada kendiliğinden
  indirilmektedir (toplam ~2,5 GB, bir kez).
- Docker Desktop'ta en az 4 GB bellek ayrılmış olmalıdır (Settings → Resources).

## 2. Tek komutla çalıştırma

Repo klasöründe:

```bash
docker compose up --build
```

1 koordinatör (gerçek embedding modeliyle), 5 depolama düğümü ve dil modeli
başlamaktadır. Düğümler kendiliğinden kümeye katılmakta ve birbirlerine selam
göndermektedir. Durdurmak için Ctrl+C'ye basınız.

Arka planda çalıştırmak ve günlükleri izlemek için:

```bash
docker compose up --build -d
docker compose logs -f koordinator
docker compose logs -f dugum
```

## 3. Masalınızı yükleme ve soru sorma

Grubunuza verilen `grup-NN.txt` dosyasını `veri/` klasörüne kopyalayınız. Sonra:

```bash
docker compose exec koordinator bash /kod/scripts/yukle.sh /kod/veri/grup-NN.txt
docker compose exec koordinator bash /kod/scripts/sor.sh "ASK 3 Kahramanın atının adı neydi?"
docker compose exec koordinator bash /kod/scripts/sor.sh "ANSWER 5 Kahramanın atının adı neydi?"
docker compose exec koordinator bash /kod/scripts/sor.sh STATS
```

Masalınız gelene kadar `veri/ornek-masal.txt` dosyası kullanılabilir; örnek
sorular ve beklenen cevaplar `veri/ornek-sorular.txt` dosyasındadır.
Bütün soruları tek seferde sormak ve beklenen cevabın bulunup bulunmadığını görmek için:

```bash
docker compose exec koordinator yuk soru-testi /kod/veri/ornek-sorular.txt          # yalnızca ASK
docker compose exec koordinator yuk soru-testi -answer /kod/veri/ornek-sorular.txt  # ANSWER da (yavaş)
```

Hazır `BellekDepo` ile 25 sorunun 21'inde doğru cümle ilk 5 sonuç içinde gelmektedir. Kendi
kodunuzla da aynı sonuç alınmalıdır. Kendi masalınız için aynı biçimde (`soru<TAB>beklenen`)
bir soru dosyası yazabilirsiniz.

Komutları elle yazmak için koordinatöre bağlanınız:

```bash
docker compose exec koordinator nc localhost 7000
```

Embedding modelinin metinleri nasıl sayılara çevirdiğini kümeden bağımsız görmek için:

```bash
docker compose exec koordinator vektorle /kod/veri/ornek-masal.txt
docker compose exec koordinator vektorle -sor "Değerli eşyayı kim çaldı?" /kod/veri/ornek-masal.txt
```

## 4. Kümeyle oynama

| Amaç | Komut |
|---|---|
| Düğüm sayısını 8 yapmak | `docker compose up -d --scale dugum=8` |
| 3. düğümü `kill -9` ile öldürmek | `docker kill -s KILL vektor-deposu-dugum-3` |
| 3. düğümü yeniden başlatmak | `docker start vektor-deposu-dugum-3` |
| Koordinatörü öldürmek | `docker kill -s KILL vektor-deposu-koordinator-1` |
| Embedder'ı öldürmek | `docker compose exec koordinator pkill -9 -f model-embedder` |
| 3. düğümün sistem çağrılarını izlemek | `docker compose exec --index 3 dugum sh -c 'strace -f -p $(pidof dugum)'` |
| 3. düğümün veri klasörüne bakmak | `docker compose exec --index 3 dugum ls -l /veri/dugum-3` |
| Kümeyi durdurmak (veriler kalır) | `docker compose down` |
| Kümeyi verileriyle birlikte silmek | `docker compose down -v` |

### 4.1 Ölçüm araçları

Ölçümler (ödev metni, bölüm 8) için şu araçlar hazır verilmektedir. Yük ölçümlerinde
`.env` dosyasında `EMBEDDER=sahte-embedder` kullanınız; gerçek model cümle başına 30–100 ms
harcadığı için sizin kodunuzun süresini gölgelemektedir.

| Amaç | Komut | Ölçüm |
|---|---|---|
| 10.000 ADD gönderip saniyedeki ADD sayısını ve gecikmeyi ölçmek | `docker compose exec koordinator yuk ekle -n 10000 -es 8` | M2 |
| 100 ASK gönderip gecikme dağılımını ölçmek | `docker compose exec koordinator yuk sor -n 100 -k 10` | M1, M4 |
| Bir düğümün sistem çağrılarını bir komut süresince saymak | `bash scripts/strace-dugum.sh 1 yuk ekle -n 1000 -es 1` | M3 |
| Bir dosyanın yüzde kaçının sayfa önbelleğinde olduğunu görmek | `docker compose exec --index 1 dugum onbellek durum /veri/dugum-1/vektor.dat` | M1, M5 |
| Bir dosyayı önbellekten atmak (soğuk önbellek; root gerekmez) | `docker compose exec --index 1 dugum onbellek bosalt /veri/dugum-1/vektor.dat` | M1, M5 |
| Bir komutun süresini, CPU zamanını ve page fault sayılarını görmek | `/usr/bin/time -v <komut>` | M1, M5 |

- `yuk ekle` her seferinde aynı cümleleri üretmektedir (`-tohum`); id'ler `-ilk` ile verilmektedir. Aynı id ikinci kez gönderilirse `ERROR VAR` alınmaktadır.
- `yuk` bilgisayarınızdan da çalıştırılabilmektedir: `go run ./cmd/yuk -adres 127.0.0.1:7000 sor -n 100`.
- `onbellek bosalt`, `posix_fadvise(POSIX_FADV_DONTNEED)` ile yalnızca verilen dosyanın sayfalarını atmaktadır; `echo 3 > /proc/sys/vm/drop_caches` gibi bütün sistemi etkilememekte ve Docker Desktop'ta da çalışmaktadır. Ardından `onbellek durum` ile %0'a indiği doğrulanmalıdır.
- `strace-dugum.sh` çıktısı `strace-dugum-<no>.txt` dosyasına da yazılmaktadır. R=2 ve 5 düğümde her kayıt yalnızca 2 düğüme gittiği için seçilen düğüm isteklerin bir kısmını görmektedir.

## 5. Ayarlar

`.env` (docker compose kendiliğinden okumaktadır):

| Değişken | Değerler |
|---|---|
| `DUGUM_SAYISI` | düğüm sayısı (varsayılan 5) |
| `DEPO` | `bellek` (hazır) · `disk` (Görev A) |
| `EMBEDDER` | `model-embedder` (gerçek model) · `sahte-embedder` (testler, hızlı ve deterministik) |

`kume.conf` (koordinatör):

| Değişken | Değerler |
|---|---|
| `KOPYA` | her kaydın kaç düğümde saklanacağı, R (varsayılan 2) |
| `YERLESIM` | `basit` (hazır) · `shard` (Görev B) |

Ayar değiştirildikten sonra `docker compose up --build -d` komutunu tekrar çalıştırınız.

## 6. Geliştirme döngüsü

Kodu değiştirdikten sonra yalnızca şu komut yeterlidir; değişen imajlar yeniden
derlenmekte ve değişen konteynerler yeniden başlatılmaktadır:

```bash
docker compose up --build -d
```

Docker Compose olmadan, process'ler hâlinde (strace ve `kill -9` denemeleri için
en kolay yol) `go-baslangic` ortamının içinde:

```bash
bash scripts/yerel-kume.sh 3 disk        # 1 koordinatör + 3 düğüm, sahte-embedder ile
kill -9 $(cat veri/log/dugum-2.pid)
strace -f -e trace=write,fsync -p $(cat veri/log/dugum-1.pid)
bash scripts/yerel-kume.sh durdur
```

## 7. Grupta çok makineli çalıştırma

Gruplar 3–4 kişiden oluşmaktadır; sistem en az iki makinede çalıştırılmaktadır.
Makineler iki türe ayrılmaktadır:

| Makine | Sayı | Çalışan | Script |
|---|---|---|---|
| Dil modeli makinesi | 1 | llama.cpp sunucusu (port 8081) | `scripts/dil-modeli.sh` |
| Küme makineleri | en az 1 | koordinatör (yalnızca birinde, port 7000/7001) ve düğümler (port 7101–7109) | `scripts/kume-makinesi.sh` |

**Her grup dil modelini kendi bilgisayarlarından birinde çalıştırmaktadır;** bölüm
tarafından ortak bir dil modeli sunucusu verilmemektedir. Ekran kartı
gerekmemektedir: Qwen3.5-4B (`orta`) yalnızca işlemciyle de çalışmaktadır (dizüstü
bir işlemcide bir cevap yaklaşık 10–30 saniye). **Dil modeli makinesi olarak belleği
en fazla olan (en az 8 GB) bilgisayarı seçiniz.** Grupta NVIDIA ekran kartlı bir
bilgisayar varsa o seçilip 9B modeli (`buyuk --gpu`) kullanılabilmektedir. Grup
sayısına göre dağılım şöyledir:

| Grup | Dil modeli makinesi | Küme makineleri |
|---|---|---|
| 3 kişi | A | B: koordinatör ve düğümler; C: düğümler |
| 4 kişi | A | B: koordinatör ve düğümler; C ve D: düğümler |

Dil modeli makinesi de isterse düğüm çalıştırabilmektedir (düğümler az bellek
kullanmaktadır). Bütün makineler aynı ağda olmalı ve güvenlik duvarı ilgili
portlara izin vermelidir.

### 7.1 Dil modeli makinesi

```bash
bash scripts/dil-modeli.sh kucuk         # Qwen3.5-0.8B, indirme yok, ~1,5 GB RAM
bash scripts/dil-modeli.sh orta          # Qwen3.5-4B, ~3 GB bir kez indirilir, ~4 GB RAM (önerilen)
bash scripts/dil-modeli.sh buyuk --gpu   # Qwen3.5-9B, ~5,7 GB, NVIDIA ekran kartıyla
```

Script modeli indirmekte (SHA-256 ile doğrulamaktadır), sunucuyu başlatmakta,
bir deneme sorusu göndermekte ve koordinatör makinesinde çalıştırılacak komutu
basmaktadır. Sunucu arka planda çalışmaya devam etmektedir:

```bash
bash scripts/dil-modeli.sh dene          # bir soru gönderip süresini ölçer
docker logs -f vektor-dil-modeli         # günlükler
bash scripts/dil-modeli.sh durdur
```

### 7.2 Küme makineleri

Koordinatör makinesinde (dil modeli 10.0.0.7'de çalışıyorsa):

```bash
bash scripts/kume-makinesi.sh koordinator 10.0.0.7
```

Her düğüm **ayrı bir terminalde** başlatılmaktadır; koordinatör makinesi de
düğüm çalıştırabilmektedir. Koordinatörün IP'si 10.0.0.5 ise:

```bash
bash scripts/kume-makinesi.sh dugum 10.0.0.5 1     # 1. terminal
bash scripts/kume-makinesi.sh dugum 10.0.0.5 2     # 2. terminal
```

Düğümün adı makinenin IP'sinin son sayısından ve düğüm numarasından
oluşmaktadır: 10.0.0.12 makinesindeki 2. düğüm `dugum-122` adını almakta ve
7102 portunu dinlemektedir. Aynı komut tekrar çalıştırıldığında düğüm aynı
kimlikle ve aynı veri klasörüyle kümeye geri dönmektedir.

| Amaç | Komut |
|---|---|
| Düğümü `kill -9` ile öldürmek | `docker kill -s KILL dugum-122` |
| Düğümü düzgünce durdurmak | düğümün terminalinde Ctrl+C |
| Düğümün sistem çağrılarını izlemek | `docker exec dugum-122 sh -c 'strace -f -p $(pidof dugum)'` |
| Bu makinedeki kümeyi durdurmak | `bash scripts/kume-makinesi.sh durdur` |

Depo türü `.env` dosyasındaki `DEPO` değişkeninden alınmaktadır. IP
kendiliğinden bulunamazsa (Windows/WSL'de) `ipconfig` ile bakılan adres
verilmelidir:

```bash
IP=10.0.0.12 bash scripts/kume-makinesi.sh dugum 10.0.0.5 1
```

Tek başına geliştirme yaparken (dil modeli makinesine erişim yokken) koordinatör
`yok` ile başlatılabilmektedir; o durumda ANSWER dışındaki bütün komutlar
çalışmaktadır:

```bash
bash scripts/kume-makinesi.sh koordinator yok
```

## 8. gRPC kodunun yeniden üretilmesi

`proto/kume.proto` değiştirilirse `kumepb/` yeniden üretilmelidir. `protoc`,
`protoc-gen-go` ve `protoc-gen-go-grpc` kurulu bir ortamda:

```bash
protoc --go_out=. --go_opt=module=vektordeposu --go-grpc_out=. --go-grpc_opt=module=vektordeposu proto/kume.proto
```

Değişikliğin gerekçesi README'nize yazılmalıdır.
