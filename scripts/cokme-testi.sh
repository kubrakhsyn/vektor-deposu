#!/usr/bin/env bash
# Çökme testi: T2, T3 ve T4 senaryolarını otomatik çalıştırır, her biri için
# GECTI ya da KALDI yazar. Hepsi geçerse çıkış kodu 0, değilse 1 olur.
#
# Kullanım (repo klasöründe):
#   bash scripts/cokme-testi.sh            docker varsa "docker", yoksa "yerel"
#   bash scripts/cokme-testi.sh docker     küme docker compose ile açılır
#   bash scripts/cokme-testi.sh yerel      küme aynı makinede ayrı process'ler olur
#                                          (Go kurulu Linux ya da sysprog-go konteyneri)
#
# Senaryolar (ödev metni, bölüm 7). Küme: 5 düğüm, R=2, disk, sahte-embedder.
#   T2  10.000 ADD → bir düğüm kill -9 → 10.000 GET doğru, 20 ASK 10 aynı
#   T3  ADD sürerken rastgele düğüm kill -9 → yeniden başlat → OK almış her id okunur
#   T4  5.000 ADD → ADD sürerken koordinatör kill -9 → yeniden başlat → OK almış her
#       id okunur, yeni ADD'ler çalışır
#
# Kendi kayıtlarınız silinmez: docker'da ayrı bir proje adı (cokme-testi) ve ayrı
# volume'ler, yerelde geçici bir klasör kullanılır. İkisi de bitince silinir.
#
# Dosyanın iki bölümü var:
#   1. İstemci: ADD, GET ve ASK gönderir. docker'da koordinatör konteynerinin
#      İÇİNDE çalışır (script kendini "_ekle", "_oku" gibi komutlarla çağırır).
#   2. Senaryolar: kümeyi açar, process öldürür, istemciyi çağırır, karar verir.
# 2. bölüm Mac'teki eski bash (3.2) ile de çalışacak biçimde yazıldı.
set -uo pipefail
export LC_ALL=C             # harfleri bayt olarak karşılaştır (hızlı ve her yerde aynı)
export MSYS_NO_PATHCONV=1   # Windows Git Bash "/kod/..." yolunu değiştirmesin

# ==================== 1. İstemci ====================

KLASOR=${COKME_KLASOR:-/tmp/cokme-testi} # gönderilen id'ler ve cevaplar burada durur
PORT=${COKME_PORT:-7000}
ES=8 # aynı anda kaç bağlantı

KISI=("Değirmenci" "Çoban" "Tüccar" "Demirci" "Elçi" "Ebe" "Şarkıcı" "Kayıkçı" "Muhafız" "Kraliçe")
YER=("nehirde" "pazarda" "dağda" "kulede" "ormanda" "limanda" "handa" "bağda" "köprüde" "avluda")
NESNE=("yüzük" "at" "harita" "buğday" "mektup" "kazan" "altın" "şal" "kılıç" "güvercin")
FIIL=("buldu" "sattı" "sakladı" "kaybetti" "onardı" "çaldı" "taşıdı" "verdi" "gördü" "aldı")

# metin <id>: M değişkenine bu id'nin metnini koyar. Aynı id hep aynı metni verir,
# bu yüzden GET'ten sonra beklenen metni yeniden hesaplayıp karşılaştırabiliyoruz.
metin() {
    M="Kayıt $1: ${KISI[$1 % 10]} ${YER[$1 / 10 % 10]} ${NESNE[$1 / 100 % 10]} ${FIIL[$1 / 1000 % 10]}."
}

# ekle_isci <ad> <ilk> <son> <sıra>: tek bağlantıdan, cevabı bekleyerek ADD gönderir.
# Her cevabı hemen dosyaya yazar. Koordinatör ölürse o ana kadarki OK'ler kaybolmaz.
ekle_isci() {
    local id cevap
    exec 3<>"/dev/tcp/127.0.0.1/$PORT" || return
    for ((id = $2 + $4; id <= $3; id += ES)); do
        [[ -e $KLASOR/$1.dur ]] && break
        metin "$id"
        printf 'ADD %s %s\n' "$id" "$M" >&3 || break
        IFS= read -r -t 60 cevap <&3 || break # bağlantı koptu: cevap yok, OK sayılmaz
        printf '%s %s\n' "$id" "$cevap" >>"$KLASOR/$1.cevap.$4"
    done
}

# oku_isci <ad> <sıra>: <ad>.ok dosyasındaki id'lerden payına düşenleri GET ile okur,
# metni yanlış olanları yazar.
oku_isci() {
    local id cevap
    exec 3<>"/dev/tcp/127.0.0.1/$PORT" || { echo "bağlanamadı"; return; }
    while read -r id; do
        metin "$id"
        cevap="(cevap yok)"
        printf 'GET %s\n' "$id" >&3
        IFS= read -r -t 30 cevap <&3
        [[ $cevap == "TEXT $M" ]] || echo "$id $cevap"
    done < <(awk -v s="$2" -v es="$ES" 'NR % es == s' "$KLASOR/$1.ok")
}

case ${1:-} in
_ekle) # _ekle <ad> <ilk> <son>
    mkdir -p "$KLASOR"
    rm -f "${KLASOR:?}/${2:?}".* # aynı adla yapılmış önceki denemenin cevapları
    for ((w = 0; w < ES; w++)); do ekle_isci "$2" "$3" "$4" "$w" & done
    wait
    exit 0 ;;
_dur) # _dur <ad>: süren _ekle'yi durdurur
    touch "$KLASOR/$2.dur"
    exit 0 ;;
_oklar) # _oklar <ad>: OK almış id'leri <ad>.ok dosyasına yazar, "OK sayısı, diğerleri" basar
    cat "$KLASOR/$2".cevap.* 2>/dev/null |
        awk -v f="$KLASOR/$2.ok" 'BEGIN { printf "" >f }
            NF == 2 && $2 == "OK" { print $1 >f; ok++; next } { h++ }
            END { print ok + 0, h + 0 }'
    exit 0 ;;
_oku) # _oku <ad>: OK almış bütün id'leri okur, yanlış olanları basar
    [[ -s $KLASOR/$2.ok ]] || { echo "0 (OK listesi boş)"; exit 0; }
    for ((w = 0; w < ES; w++)); do oku_isci "$2" "$w" & done
    wait
    exit 0 ;;
_sor) # _sor: 20 sabit ASK 10. Başlık satırları "#" ile başlar.
    exec 3<>"/dev/tcp/127.0.0.1/$PORT" || exit 1
    for ((i = 0; i < 20; i++)); do
        printf 'ASK 10 %s %s ne %s?\n' "${KISI[i % 10]}" "${YER[i * 7 % 10]}" "${FIIL[i / 2]}" >&3
        IFS= read -r -t 30 satir <&3 || exit 1
        echo "# $satir"
        [[ $satir == "RESULTS "* ]] || continue
        read -r _ n _ <<<"$satir"
        for ((j = 0; j < n; j++)); do
            IFS= read -r -t 30 satir <&3 || exit 1
            echo "soru $((i + 1)): $satir"
        done
    done
    exit 0 ;;
_stats)
    { exec 3<>"/dev/tcp/127.0.0.1/$PORT"; } 2>/dev/null || exit 1
    printf 'STATS\nQUIT\n' >&3
    grep -v '^BYE$' <&3
    exit 0 ;;
esac

# ==================== 2. Senaryolar ====================

cd "$(dirname "$0")/.." || exit 1

DUGUM=5
T2_KAYIT=${T2_KAYIT:-10000}
T4_KAYIT=${T4_KAYIT:-5000}
PROJE=cokme-testi

if command -v docker >/dev/null 2>&1; then varsayilan=docker; else varsayilan=yerel; fi
KIP=${1:-$varsayilan}
case $KIP in docker | yerel) ;; *) sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;; esac

GECICI=$(mktemp -d) || exit 1

compose() { docker compose -p "$PROJE" "$@" </dev/null; }

# ---- Kümeyi açma, process öldürme ve yeniden başlatma: iki kip için ayrı ----
#
#   oldur <ad>    kill -9            baslat <ad>   yeniden başlatır
#   ayakta <ad>   çalışıyor mu?      <ad>: koordinator, dugum-1 ... dugum-5

if [[ $KIP == docker ]]; then
    export DEPO=disk EMBEDDER=sahte-embedder URETICI= # .env'deki değerlerin yerine geçer
    istemci() { compose exec -T koordinator bash /kod/scripts/cokme-testi.sh "$@"; }
    kume_ac() {
        if ! grep -q '^YERLESIM=shard' kume.conf || ! grep -q '^KOPYA=2' kume.conf; then
            echo "HATA: kume.conf dosyasında YERLESIM=shard ve KOPYA=2 olmalı" >&2
            return 1
        fi
        compose down -v >/dev/null 2>&1 # yarıda kesilmiş önceki testten kalanlar
        # Önce koordinatör, o cevap verince düğümler. Hepsi birlikte başlatılırsa bir
        # düğüm "koordinator" adı Docker'ın DNS'ine girmeden açılabiliyor. O zaman kendi
        # IP'sini bulamayıp 127.0.0.1 ilan ediyor (cmd/dugum/main.go, kendiAdresim) ve
        # CANLI göründüğü hâlde koordinatör ona ulaşamıyor: ASK 4/5 dönüyor.
        # Dil modeli (uretici) gerekmediği için hiç açılmıyor.
        if ! { compose build koordinator dugum && compose up -d koordinator && koordinator_bekle &&
            compose up -d --scale dugum=$DUGUM koordinator dugum; } >"$GECICI/kurulum.log" 2>&1; then
            tail -5 "$GECICI/kurulum.log" >&2
            echo "HATA: küme açılamadı. Asıl kümeniz çalışıyorsa önce: docker compose down" >&2
            echo "      Mac'te 7000 portunu AirPlay Alıcısı kullanıyor olabilir (Sistem Ayarları)." >&2
            return 1
        fi
    }
    koordinator_bekle() {
        local i
        for ((i = 0; i < 30; i++)); do istemci _stats && return 0; sleep 1; done
        echo "koordinatör 30 saniyede cevap vermedi"
        return 1
    }
    kume_kapat() { compose down -v >/dev/null 2>&1; }
    gunluk() { compose logs --no-color; }
    konteyner() { if [[ $1 == koordinator ]]; then echo "$PROJE-koordinator-1"; else echo "$PROJE-$1"; fi; }
    oldur() { docker kill -s KILL "$(konteyner "$1")" >/dev/null; }
    baslat() { docker start "$(konteyner "$1")" >/dev/null; }
    ayakta() { [[ $(docker inspect -f '{{.State.Running}}' "$(konteyner "$1")") == true ]]; }
else
    export COKME_KLASOR=$GECICI/istemci COKME_PORT=17000
    istemci() { bash scripts/cokme-testi.sh "$@"; }
    kume_ac() {
        go build -buildvcs=false -o "$GECICI/bin/" ./cmd/... || return 1
        export PATH=$GECICI/bin:$PATH
        export YERLESIM=shard KOPYA=2 EMBEDDER=sahte-embedder URETICI= VERI=$GECICI/koordinator
        baslat koordinator
        sleep 1
        local i
        for ((i = 1; i <= DUGUM; i++)); do baslat "dugum-$i"; done
    }
    kume_kapat() {
        local f
        for f in "$GECICI"/*.pid; do [[ -f $f ]] && kill -9 "$(cat "$f")" 2>/dev/null; done
    }
    gunluk() { cat "$GECICI"/*.log; }
    oldur() { kill -9 "$(cat "$GECICI/$1.pid")"; }
    ayakta() { kill -0 "$(cat "$GECICI/$1.pid")" 2>/dev/null; }
    baslat() { # Parantez: process bu script'in işi sayılmasın, "Killed" yazısı çıkmasın.
        if [[ $1 == koordinator ]]; then
            (koordinator -conf kume.conf -istemci 127.0.0.1:17000 -kume 127.0.0.1:17001 \
                >>"$GECICI/$1.log" 2>&1 & echo $! >"$GECICI/$1.pid")
        else
            (dugum -ad "$1" -koordinator 127.0.0.1:17001 -dinle "127.0.0.1:1710${1#dugum-}" \
                -veri "$GECICI/{ad}" -depo disk >>"$GECICI/$1.log" 2>&1 & echo $! >"$GECICI/$1.pid")
        fi
    }
fi

HATA=0
bitir() {
    trap - EXIT INT TERM
    if [[ $HATA != 0 ]]; then
        gunluk >"$GECICI.log" 2>&1 && echo "Kümenin günlükleri: $GECICI.log"
    fi
    kume_kapat
    rm -rf "${GECICI:?}"
    exit "$HATA"
}
trap bitir EXIT
trap 'HATA=130; exit 130' INT TERM

# ---- Yardımcılar ----

bilgi() { echo "  $(date +%H:%M:%S) $*"; }

# canli_bekle <sayı>: tam bu kadar düğüm CANLI olana kadar bekler (en fazla ~60 sn).
canli_bekle() {
    local i n
    for ((i = 0; i < 60; i++)); do
        n=$(istemci _stats 2>/dev/null | grep -c ' CANLI ')
        [[ $n == "$1" ]] && return 0
        sleep 1
    done
    return 1
}

# ok_bekle <ad> <sayı>: süren yükte en az bu kadar OK birikene kadar bekler (~2 dk).
ok_bekle() {
    local i ok
    for ((i = 0; i < 240; i++)); do
        read -r ok _ <<<"$(istemci _oklar "$1")"
        [[ ${ok:-0} -ge $2 ]] && return 0
        sleep 0.5
    done
    return 1
}

# hepsi_ok <ad> <ilk> <adet>: kayıtları ekler, hepsi OK almadıysa NEDEN'i doldurur.
hepsi_ok() {
    local ok
    istemci _ekle "$1" "$2" $(($2 + $3 - 1))
    read -r ok _ <<<"$(istemci _oklar "$1")"
    [[ $ok == "$3" ]] || { NEDEN="$3 ADD'den yalnızca ${ok:-0} tanesi OK aldı"; return 1; }
}

# hepsi_okunur <ad> <açıklama>: OK almış her id'yi okur, yanlış varsa NEDEN'i doldurur.
hepsi_okunur() {
    local n
    if ! istemci _oku "$1" >"$GECICI/yanlis"; then NEDEN="$2: GET çalıştırılamadı"; return 1; fi
    n=$(grep -c . "$GECICI/yanlis")
    [[ $n == 0 ]] && return 0
    NEDEN="$2: OK almış $n id okunamadı: $(sort -n "$GECICI/yanlis" | awk 'NR <= 10 { printf "%s ", $1 }')"
    return 1
}

# sor <dosya>: 20 sorunun sonuçları. Başlıkları (kaç düğüm cevap verdi) ayrı tutar,
# çünkü düğüm ölünce 5/5 yerine 4/5 olması normaldir.
sor() {
    istemci _sor >"$1.ham" || return 1
    grep '^#' "$1.ham" >"$1.baslik"
    grep -v '^#' "$1.ham" >"$1"
}

ayni_mi() { [[ "$(cat "$1")" == "$(cat "$2")" ]]; }

rastgele() { echo $((RANDOM % DUGUM + 1)); }

# ---- T2 ----

t2() {
    bilgi "T2: $T2_KAYIT kayıt ekleniyor"
    hepsi_ok t2 1 "$T2_KAYIT" || return 1
    sleep 3 # STATS'taki sayılar 2 saniyede bir yenileniyor
    istemci _stats | sed 's/^/           /'

    sor "$GECICI/once" || { NEDEN="ASK çalışmadı"; return 1; }
    # Karşılaştırmanın anlamlı olması için ilk cevapların tam (5/5) olması gerekir.
    local eksik; eksik=$(grep -v '^# RESULTS 10 5/5$' "$GECICI/once.baslik" | sort | uniq -c | tr -s ' \n' ' ')
    [[ -z $eksik ]] || { NEDEN="düğüm öldürülmeden önce tam olmayan ASK cevabı var:$eksik"; return 1; }

    local d; d=$(rastgele)
    bilgi "T2: dugum-$d kill -9 ile öldürülüyor"
    oldur "dugum-$d" || { NEDEN="dugum-$d öldürülemedi"; return 1; }
    sor "$GECICI/sonra" || { NEDEN="düğüm ölünce ASK çalışmadı"; return 1; }
    ayni_mi "$GECICI/once" "$GECICI/sonra" || { NEDEN="düğüm ölünce ASK sonuçları değişti"; return 1; }

    bilgi "T2: $T2_KAYIT kayıt okunuyor"
    hepsi_okunur t2 "bir düğüm ölüyken" || return 1

    # Aynı sorular bir de düğüm OLU sayıldıktan sonra (6 saniye).
    canli_bekle $((DUGUM - 1)) || { NEDEN="ölen düğüm OLU görünmedi"; return 1; }
    sor "$GECICI/sonra" || { NEDEN="düğüm OLU iken ASK çalışmadı"; return 1; }
    ayni_mi "$GECICI/once" "$GECICI/sonra" || { NEDEN="düğüm OLU sayılınca ASK sonuçları değişti"; return 1; }

    baslat "dugum-$d"
    canli_bekle $DUGUM || { NEDEN="dugum-$d yeniden açılmadı"; return 1; }
}

# ---- T3 ----

# t3_yuk_altinda <düğüm>: yük sürerken düğümü öldürür, OLU olunca geri başlatır.
t3_yuk_altinda() {
    local ok
    ok_bekle t3 500 || { NEDEN="yük başlamadı"; return 1; }
    bilgi "T3: yük sürerken $1 kill -9 ile öldürülüyor"
    oldur "$1" || { NEDEN="$1 öldürülemedi"; return 1; }
    canli_bekle $((DUGUM - 1)) || { NEDEN="ölen düğüm OLU görünmedi"; return 1; }
    bilgi "T3: $1 yeniden başlatılıyor (yük sürüyor)"
    baslat "$1"
    canli_bekle $DUGUM || { NEDEN="$1 yeniden açılmadı"; return 1; }
    read -r ok _ <<<"$(istemci _oklar t3)"
    ok_bekle t3 $((ok + 500)) || { NEDEN="düğüm dönünce ADD'ler ilerlemedi"; return 1; }
}

t3() {
    local d e yuk ok hata sonuc
    d=$(rastgele)
    bilgi "T3: ADD yükü başlıyor"
    istemci _ekle t3 1000001 1999999 & # _dur gelene kadar sürer
    yuk=$!
    t3_yuk_altinda "dugum-$d"
    sonuc=$?
    istemci _dur t3
    wait "$yuk"
    [[ $sonuc == 0 ]] || return 1

    read -r ok hata <<<"$(istemci _oklar t3)"
    bilgi "T3: $ok ADD OK aldı, $hata ADD hata aldı; OK alanlar okunuyor"
    hepsi_okunur t3 "düğüm geri döndükten sonra" || return 1

    # GET ilk sağlam kopyada durur, yani yukarıdaki okuma geri dönen düğümün
    # kopyalarını denememiş olabilir. BAŞKA bir düğümü öldürünce ortak kayıtlar
    # yalnızca geri dönen düğümden okunabilir.
    e=$((d % DUGUM + 1))
    bilgi "T3: geri dönen düğümün kopyaları için dugum-$e öldürülüp yeniden okunuyor"
    oldur "dugum-$e" || { NEDEN="dugum-$e öldürülemedi"; return 1; }
    hepsi_okunur t3 "dugum-$d döndükten sonra dugum-$e ölüyken" || return 1
    canli_bekle $((DUGUM - 1)) || { NEDEN="dugum-$e OLU görünmedi"; return 1; }
    baslat "dugum-$e"
    canli_bekle $DUGUM || { NEDEN="dugum-$e yeniden açılmadı"; return 1; }
}

# ---- T4 ----

t4() {
    local yuk ok
    bilgi "T4: $T4_KAYIT kayıt ekleniyor"
    hepsi_ok t4 2000001 "$T4_KAYIT" || return 1

    istemci _ekle t4yuk 3000001 3999999 2>/dev/null &
    yuk=$!
    ok_bekle t4yuk 200 || { NEDEN="yük başlamadı"; istemci _dur t4yuk; wait "$yuk"; return 1; }
    bilgi "T4: yük sürerken koordinatör kill -9 ile öldürülüyor"
    oldur koordinator || { NEDEN="koordinatör öldürülemedi"; istemci _dur t4yuk; wait "$yuk"; return 1; }
    wait "$yuk" # bağlantılar koptuğu için kendiliğinden biter
    baslat koordinator
    canli_bekle $DUGUM || { NEDEN="koordinatör dönünce düğümler CANLI olmadı"; return 1; }

    read -r ok _ <<<"$(istemci _oklar t4yuk)"
    bilgi "T4: koordinatör döndü; $T4_KAYIT + $ok kayıt okunuyor"
    hepsi_okunur t4 "koordinatör döndükten sonra" || return 1
    hepsi_okunur t4yuk "koordinatör ölürken eklenenler" || return 1
    hepsi_ok t4yeni 4000001 500 || { NEDEN="koordinatör döndükten sonra $NEDEN"; return 1; }
    hepsi_okunur t4yeni "yeni eklenenler" || return 1
}

# ---- Çalıştırma ----

SONUC=
calistir() { # calistir <fonksiyon> <açıklama>
    local ad
    NEDEN=
    if "$1"; then
        SONUC="$SONUC$2:  GECTI"$'\n'
        return
    fi
    SONUC="$SONUC$2:  KALDI  ($NEDEN)"$'\n'
    HATA=1
    bilgi "KALDI: $NEDEN"
    # Sonraki senaryo sağlam kümeyle başlasın diye ölü kalanları geri açıyoruz.
    for ad in koordinator dugum-1 dugum-2 dugum-3 dugum-4 dugum-5; do
        ayakta "$ad" || baslat "$ad"
    done
    canli_bekle $DUGUM
}

echo "Çökme testi ($KIP): $DUGUM düğüm, R=2, disk, sahte-embedder"
bilgi "küme açılıyor (ilk seferde birkaç dakika sürebilir)"
kume_ac || { HATA=1; exit 1; }
canli_bekle $DUGUM || { echo "HATA: $DUGUM düğüm kümeye katılmadı" >&2; HATA=1; exit 1; }

if [[ $KIP == docker ]] && istemci _stats | grep ' 127\.0\.0\.1:'; then
    echo "HATA: yukarıdaki düğüm 127.0.0.1 adresini ilan etti, koordinatör ona ulaşamaz." >&2
    HATA=1; exit 1
fi

calistir t2 "T2 (1 düğüm kill -9, $T2_KAYIT GET + 20 ASK)"
calistir t3 "T3 (yük altında kill -9 ve yeniden başlatma)"
calistir t4 "T4 (koordinatör kill -9, $T4_KAYIT kayıt + yeni ADD)"

echo
printf '%s' "$SONUC"
exit "$HATA"
