---
description: "IPTV OS panelinizi kurun, giriş yapın ve arayüzde yolunuzu bulun; hangi rolün neyi gördüğü ve neye yetkili olduğuna dair bir genel bakışla."
---

# Başlarken

Bu bölüm panelinizi nasıl kuracağınızı, nasıl giriş yapacağınızı ve arayüzde
yolunuzu nasıl bulacağınızı anlatır. Sonunda rollere dair bir genel bakış var:
panelde kim neyi görür ve neye yetkilidir.

> **Dil:** Kılavuzun diğer bölümleri şimdilik yalnızca İngilizce. Bu sayfadaki
> bağlantılar İngilizce bölümlere gider.

---

## 1. Tek cümlede kavramlar

| Kavram | Nedir |
|---|---|
| **Yönetici paneli** | Sizin ve ekibinizin paneli. Kanalları, hatları, paketleri, sunucuları ve ayarları burada yönetirsiniz. |
| **Bayi paneli** | Bayileriniz için ayrı bir panel. Bayiler orada kredi karşılığında hat satar ve yalnızca kendi müşterilerini görür. |
| **Erişim kodu** | Panel adresinin gizli kısmı, ör. `https://panel.example.com/<kod>/login`. İki panelin her birinin kendi kodu vardır. |
| **Sahip** | Sahip hesabı. Kurulum sırasında oluşturulur ve her şeye yetkilidir. |
| **Ekip** | Yönetici panelinde çalışan tüm hesaplar: Sahip, Yönetici, Personel, İzleyici (salt okunur). |

Bilmekte fayda var:

- Ekip hesapları **yalnızca yönetim panelinde**, bayiler **yalnızca bayi
  panelinde** giriş yapar. Yanlış panelde deneyen, yanlış şifredeki mesajın
  aynısını görür.
- Bir bölümde **Bölüm › Sayfa** yazıyorsa, onu soldaki menüde orada bulursunuz.

---

## 2. Paneli kurun

Paneli ilk kez açtığınızda **Paneli kurun** sayfası gelir. Orada bu paneli
yöneten hesabı (**Sahip**) oluşturursunuz. Başka yöneticileri daha sonra
**Ayarlar › Ekip** altında davet edebilirsiniz.

> **Kurulum anahtarı** kurulumun sonunda sunucuda bir kez gösterilir. Sahip hesabını henüz oluşturmadıysanız sunucuda `sudo iptvos setup-token` komutuyla tekrar görüntüleyebilirsiniz.

Kurulum anahtarıyla şöyle ilerlersiniz:

1. **Kurulum anahtarı**'nı girin. Göz simgesi (**Göster**) yazdığınızı gösterir.
2. **Kullanıcı adı**: 3–32 karakter; harf, rakam, nokta, tire ve alt çizgiye
   izin verilir.
3. **E-posta**: şifrenizi daha sonra bu adres üzerinden sıfırlayabilirsiniz.
4. **Şifre**: en az 10 karakter. Altındaki gösterge şifreyi **Zayıf**'tan
   **Güçlü**'ye kadar derecelendirir. Birkaç kelimeden oluşan bir parola cümlesi
   iyi bir seçimdir.
5. **Hesap oluştur ve giriş yap**'a tıklayın.

Hemen giriş yapmış olursunuz ve genel bakış sayfasına gelirsiniz. Bundan sonra
**Paneli kurun** sayfası yoktur: yeniden açtığınızda giriş sayfasına
yönlendirilirsiniz.

> **"Kurulum anahtarı hatalı" hatası:** Anahtarda yazım hatası olup olmadığına
> bakın. 15 dakika içinde 10 başarısız denemeden sonra bir süre beklemeniz
> gerekir.

---

## 3. Giriş yapın

Giriş sayfası `/<erişim kodu>/login` adresindedir. **Kullanıcı adı veya
e-posta** ve **Şifre** girip **Giriş yap**'a tıklayın.

Ayarlara bağlı olarak şunları da görürsünüz:

- **"Robot değilim"**: ALTCHA spam koruması. Tarayıcıda kısa bir kontrol
  yapar; takip olmadan ve üçüncü taraf hizmeti olmadan. Siz yalnızca kutuyu
  işaretlersiniz.
- **Passkey ile giriş yap**: şifre olmadan bir passkey ile giriş (ör. parmak
  izi, yüz tanıma veya güvenlik anahtarı). Buton yalnızca tarayıcınız passkey
  destekliyorsa görünür.
- **Şifremi unuttum**: yalnızca e-posta gönderimi kuruluysa görünür.

### İki adımlı doğrulama (2FA)

**Hesabım** altında 2FA veya bir passkey kurduysanız, şifreden sonra ikinci
bir adım gelir:

1. **Doğrulama kodu**: doğrulama uygulamanızdaki 6 haneli kodu girin, ardından
   **Doğrula**.
2. Ya da **Passkey kullan**.
3. Uygulamaya erişiminiz yok mu? **Kurtarma kodu kullan**'ı seçin ve kurtarma
   kodlarınızdan birini girin. Her kod yalnızca bir kez çalışır.

Bu adım için 5 dakikanız var. Sonrasında "Giriş adımının süresi doldu" mesajını
görür ve yeniden giriş yaparsınız.

### Şifremi unuttum

1. Giriş sayfasında **Şifremi unuttum**'a tıklayın.
2. Hesabınızın e-posta adresini girin ve **Sıfırlama bağlantısı gönder**'e
   tıklayın.
3. E-postadaki bağlantıyı açın (30 dakika geçerli), **Yeni şifre** ve
   **Şifreyi tekrarla** alanlarını doldurun, ardından **Şifreyi kaydet**.

Panel, adrese ait bir hesap olmasa bile her zaman "Gelen kutunuzu kontrol edin"
yanıtını verir. Böylece kimse hangi adreslerin kayıtlı olduğunu öğrenemez.

### Çok fazla deneme

Bir hesap için 15 dakika içinde 10'dan fazla yanlış şifre (ya da bir IP
adresinden 30 deneme) olursa panel bir süre kilitlenir:
"Çok fazla deneme. Lütfen birkaç dakika bekleyip tekrar deneyin."

### Otomatik çıkış

İşlem yapılmadığında panel bir süre sonra oturumunuzu kapatır (varsayılan:
20 dakika; **Ayarlar › Güvenlik** altında, **Panellerde işlem yapılmazsa
çıkış**, bölüm [Güvenlik](/security), İngilizce). Hemen öncesinde
**Hâlâ orada mısınız?** diye sorar: **Oturumda kal** veya
**Şimdi çıkış yap**.

---

## 4. Arayüz

### Soldaki menü

Menü bölümlere ayrılmıştır. Yönetici panelinde bunlar:

| Bölüm | Orada ne bulursunuz |
|---|---|
| **İzleme** | Genel bakış, Sunucular, Restream şüphelileri, Olaylar, Canlı bağlantılar, İstatistikler |
| **Müşteriler ve satış** | Müşteriler, Hatlar, Paketler, Mağaza, Bayiler, Toplu düzenleme, Uygulamalar, VPN sunucuları |
| **Yayınlar** | Canlı yayınlar, VOD yayınları, Oluşturulan kanallar, Sağlayıcılar, EPG, Kategoriler, Bouquet'ler, Sıralama |
| **Kütüphane** | VOD OS, Filmler, Diziler ve indirmelerle ilgili her şey |
| **Destek ve Bildirimler** | Destek Talepleri, Sorun bildirimleri |
| **Ayarlar** | Ayarlar, Ekip, Bakım, Denetim günlüğü, Yenilikler, Hesabım |

Yalnızca rolünüzün açabildiği girişleri görürsünüz. Bazıları ayrıca yalnızca
uygun planla görünür (ör. **Uygulamalar**, **VPN sunucuları**). Bir girişin
yanındaki sayılar (ör. **Hatlar** veya **Destek Talepleri**'nde) canlı sayar.

Telefonda menüyü sol üstteki **Menü** simgesiyle açarsınız.

### Sekmeli gruplar

Bazı girişler birkaç sayfayı bir araya getirir, ör. **Mağaza** (Mağazalar,
Ödemeler, Mağaza istatistikleri, Bülten), **Bayiler** (Bayiler, Bayi Raporları)
ve **Bakım** (Araçlar, Yedekler ve Güncellemeler). Bir tıklama ilk sayfayı açar.
Diğerlerine sayfanın üstündeki sekmelerden ulaşırsınız.

### BETA ve ALPHA

- **Beta**: çalışır, henüz tam olarak kanıtlanmadı.
- **Alfa**: erken aşamada, hâlâ değişiyor.

Rozetler menüde girişin yanında gösterilir.

### Arama

Her sayfanın üstünde **Ara…** bulunur ya da **Ctrl K** (Mac: **⌘ K**) tuşlarına
basın. Arama şunları bulur:

- menüdeki **Sayfalar**,
- **Yeni hat**, **Yeni kanal** veya **Açık / koyu temayı değiştir** gibi
  **İşlemler**,
- kullanıcı adına göre **Hatlar**,
- ada göre **Kanallar**.

Seçmek için ↑ ↓, açmak için ↵, kapatmak için Esc kullanın.

### Sağ üst

- **Dil**: Deutsch, English, Español, Français veya Türkçe. Seçim, panelden
  aldığınız e-postalar için de geçerlidir.
- **Tema**: **Açık**, **Koyu** veya **Sistem** (cihazınızı izler).
- **Web oynatıcı**: web oynatıcıyı yeni bir sekmede açar.
- Adınız: hesabınızla (**Hesabım**'a gider) ve **Çıkış yap** ile bir menü açar.

Bayiler orada kredi bakiyelerini de görür.

---

## 5. Roller: kim neyi görür?

### Ekip (yönetim paneli)

| Rol | Neye yetkili |
|---|---|
| **Sahip** | yönetici hesapları dahil her şey. Yalnızca Sahip **Bakım › Yedekler ve Güncellemeler**'i görür ve erişim kodlarını değiştirir. Sayfanın adresini doğrudan açan diğer ekip hesapları yalnızca bir not görür. |
| **Yönetici** | Sahibin işlevleri dışında her şey. Bayi oluşturur, ama ekip hesabı oluşturmaz. |
| **Personel** | Alan başına seçtiğiniz izinlere sahip ekip üyesi (ör. destek: yalnızca hatlar ve talepler). |
| **İzleyici (salt okunur)** | salt okunur erişim, ör. destek personeli için. Şifreleri ve playlist bağlantılarını görmez. |

**Personel** için her alanda **Yok**, **Okuma** veya **Düzenleme** seçersiniz:

| Alan | Kapsar |
|---|---|
| **Hatlar ve paketler** | Müşteriler, uzatma, erişim bilgileri |
| **Kanallar** | Kanallar, kategoriler, buketler, sağlayıcılar, EPG |
| **Filmler ve diziler** | Kütüphaneler, istek listesi, indirmeler, 7/24 kanallar |
| **Talepler ve bildirimler** | Müşterilerin içerik talepleri ve sorun bildirimleri |
| **Canlı bağlantılar** | Kim ne izliyor; izleyicileri ayırma |
| **Sunucular** | Yük dengeleyiciler, sistem durumu |
| **Bayiler** | Bayi hesapları ve kredileri |
| **Ödemeler** | Siparişler, kredi paketleri, BTCPay ayarları; mağazaları da açar |
| **Mağazalar** | Mağazalar; sayfaları ve alan adları |
| **Ayarlar** | Panel ayarları, bildirimler, günlükler |
| **Denetim günlüğü** | Kim neyi değiştirdi |

Her ekip hesabı genel bakışı ve istatistikleri görür. Herkes kendi **Hesabım**
sayfasını düzenleyebilir. Ekip hesaplarının nasıl oluşturulduğu
[Ekip ve hesap](/team-and-account) bölümünde (İngilizce) anlatılır.

### Bayiler (bayi paneli)

Bütün bayilerin rolü aynıdır. Bir bayinin neler yapabileceği **bayi
grubundan** gelir (**Ayarlar › Bayi grupları**). Yeni bir panelde üç hazır grup
vardır; bunları değiştirebilir, silebilir ya da yenilerini ekleyebilirsiniz:

| Grup | Hazır ayar |
|---|---|
| **Master Reseller** | doğrudan sizinle çalışır, **Reseller** grubunda hesap açabilir, kendi markası ve DNS'i, API anahtarları. |
| **Reseller** | **Subreseller** grubunda hesap açabilir, kendi markası ve DNS'i, API anahtarları. |
| **Subreseller** | üst hesabın markası ve DNS'i altında hat satar, hesap açmaz. |

Ağacın derinlik sınırı yoktur. Bir bayi yalnızca hemen altındaki hesapları
yönetir, bütün ağacını görür ve altındaki hesaplar için her paketin kredi
fiyatını belirler. Bayiler hatları her zaman bir
**paket**ten oluşturur (bkz. [Packages](/packages) bölümü, İngilizce).

---

## 6. Sık sorulan sorular

**Panelin adresini unuttum.**
Adres erişim kodunu içerir (`/<kod>/login`). Panelinizin Sahibine sorun. Kodlar
**Ayarlar › Genel** altında **Erişim kodları** kartındadır; onları yalnızca
Sahip değiştirebilir.

**Giriş yaparken her şey doğru olduğu hâlde "Geçersiz kullanıcı adı veya
şifre." çıkıyor.**
Doğru panelde olup olmadığınızı kontrol edin: ekip hesapları yalnızca yönetim
panelinde, bayiler yalnızca bayi panelinde. Mesaj ikisini bilerek ayırt etmez.

**Giriş sayfasında "Şifremi unuttum" yok.**
E-posta gönderimi kurulmamış. Ayarları düzenleme yetkisi olan biri bunu
**Ayarlar › E-posta** altında kurar. Ardından bağlantı görünür.

**Doğrulama uygulamamın olduğu telefonu kaybettim.**
Bir kurtarma kodu veya passkey ile giriş yapın. İkisi de yoksa Sahip,
**Ayarlar › Ekip** altında hesabınız için **2FA'yı sıfırla**'yı seçebilir.

**Bu kılavuzdaki bir menü girişi bende yok.**
Rolünüz veya izinleriniz onu kapsamıyor, alan planınıza dahil değil ya da
(bayi panelinde) bayi grubunuz buna izin vermiyor.
