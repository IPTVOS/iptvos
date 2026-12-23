---
description: "Configure su panel IPTV OS, inicie sesión y oriéntese en la interfaz, con un resumen de qué ve y qué puede hacer cada rol."
---

# Primeros pasos

Este capítulo explica cómo configurar su panel, iniciar sesión y orientarse en
la interfaz. Termina con un resumen de los roles: quién ve qué y quién puede
hacer qué en el panel.

> **Idioma:** los demás capítulos del manual, por ahora, solo están en inglés.
> Los enlaces de esta página llevan a los capítulos en inglés.

---

## 1. Los conceptos en una frase

| Concepto | Qué es |
|---|---|
| **Panel de administración** | El panel para usted y su equipo. Aquí gestiona canales, líneas, paquetes, servidores y ajustes. |
| **Panel de revendedores** | Un panel aparte para sus revendedores. Allí venden líneas a cambio de créditos y solo ven a sus propios clientes. |
| **Código de acceso** | La parte secreta de la dirección del panel, p. ej. `https://panel.example.com/<código>/login`. Cada uno de los dos paneles tiene el suyo. |
| **Propietario** | La cuenta del propietario. Se crea durante la configuración y puede hacerlo todo. |
| **Equipo** | Todas las cuentas que trabajan en el panel de administración: Propietario, Administrador, Personal, Observador. |

Conviene saber:

- Las cuentas del equipo inician sesión **solo en el panel de administración**,
  los revendedores **solo en el panel de revendedores**. Quien lo intenta en el
  panel equivocado recibe el mismo mensaje que con una contraseña incorrecta.
- Cuando un capítulo dice **Sección › Página**, ahí lo encuentra en el menú de
  la izquierda.

---

## 2. Configure su panel

La primera vez que abre el panel, aparece la página **Configure su panel**. Allí
crea la cuenta que gestiona este panel (el **Propietario**). Más adelante puede
invitar a otros administradores en **Ajustes › Equipo**.

> El **token de configuración** se muestra una vez al finalizar la instalación. Si aún no ha creado la cuenta del Propietario, ejecute `sudo iptvos setup-token` en el servidor para volver a verlo.

Con un token de configuración, siga estos pasos:

1. Introduzca el **Token de configuración**. El icono del ojo (**Mostrar**)
   enseña lo que ha escrito.
2. **Nombre de usuario**: de 3 a 32 caracteres; se permiten letras, cifras,
   punto, guion y guion bajo.
3. **Correo electrónico**: con esta dirección podrá restablecer su contraseña más adelante.
4. **Contraseña**: al menos 10 caracteres. El indicador de debajo la valora de
   **Débil** a **Fuerte**. Una frase de contraseña de varias palabras funciona
   bien.
5. Haga clic en **Crear cuenta e iniciar sesión**.

Inicia sesión al instante y llega al panel principal. A partir de ese momento la
página **Configure su panel** desaparece: si vuelve a abrirla, llega a la página
de inicio de sesión.

> **Error «El token de configuración es incorrecto»:** compruebe que el token no
> tenga erratas. Tras 10 intentos fallidos en 15 minutos tendrá que esperar un
> momento.

---

## 3. Iniciar sesión

La página de inicio de sesión está en `/<código de acceso>/login`. Introduzca
**Nombre de usuario o correo electrónico** y **Contraseña** y haga clic en
**Iniciar sesión**.

Según los ajustes, también verá:

- **«No soy un robot»**: la protección antispam ALTCHA. Hace una breve
  comprobación en el navegador, sin rastreo y sin servicios de terceros. Usted
  solo marca la casilla.
- **Iniciar sesión con llave de acceso**: inicio de sesión sin contraseña con
  una llave de acceso (p. ej. huella dactilar, reconocimiento facial o llave de
  seguridad). El botón solo aparece si su navegador admite llaves de acceso.
- **¿Olvidó su contraseña?**: solo aparece si el envío de correo está
  configurado.

### Autenticación de dos factores (2FA)

Si ha configurado la 2FA o una llave de acceso (en **Mi cuenta**), después de la
contraseña viene un segundo paso:

1. **Código de verificación**: introduzca el código de 6 dígitos de su
   aplicación de autenticación y después **Verificar**.
2. O **Usar una llave de acceso**.
3. ¿No tiene acceso a la aplicación? Elija **Usar un código de recuperación** e
   introduzca uno de sus códigos de recuperación. Cada código funciona una sola
   vez.

Tiene 5 minutos para este paso. Después verá «El paso de inicio de sesión ha
caducado» y tendrá que iniciar sesión de nuevo.

### ¿Olvidó su contraseña?

1. En la página de inicio de sesión, haga clic en **¿Olvidó su contraseña?**.
2. Introduzca la dirección de correo de su cuenta y haga clic en
   **Enviar enlace**.
3. Abra el enlace del correo (válido durante 30 minutos), introduzca
   **Nueva contraseña** y **Repetir contraseña** y después
   **Establecer contraseña**.

El panel siempre responde «Revise su bandeja de entrada», aunque no exista
ninguna cuenta con esa dirección. Así nadie puede averiguar qué direcciones
existen.

### Demasiados intentos

Con más de 10 contraseñas incorrectas para una cuenta (o 30 intentos desde una
misma dirección IP) en 15 minutos, el panel se bloquea durante un tiempo:
«Demasiados intentos. Espere unos minutos e inténtelo de nuevo.»

### Cierre de sesión automático

Sin actividad, el panel cierra su sesión al cabo de un tiempo (por defecto:
20 minutos; se ajusta en **Ajustes › Seguridad**, **Cerrar sesión de los
paneles por inactividad**, capítulo [Security](/security), en inglés). Justo
antes pregunta **¿Sigue ahí?**: **Mantener la sesión** o
**Cerrar sesión ahora**.

---

## 4. La interfaz

### El menú de la izquierda

El menú está dividido en secciones. En el panel de administración son:

| Sección | Qué encuentra allí |
|---|---|
| **Supervisión** | Panel, Servidores, Sospechosos de restream, Incidentes, Conexiones en directo, Estadísticas |
| **Clientes y ventas** | Clientes, Líneas, Paquetes, Tienda, Revendedores, Edición masiva, Apps, Servidores VPN |
| **Streams** | Streams en directo, Streams VOD, Canales creados, Proveedores, EPG, Categorías, Bouquets, Orden |
| **Biblioteca** | VOD OS, Películas, Series y todo lo relacionado con las descargas |
| **Soporte e informes** | Tickets, Informes de problemas |
| **Ajustes** | Ajustes, Equipo, Mantenimiento, Registro de auditoría, Novedades, Mi cuenta |

Solo ve las entradas que su rol puede abrir. Algunas, además, solo aparecen con
el plan adecuado (p. ej. **Apps**, **Servidores VPN**). Los números junto a una
entrada (p. ej. en **Líneas** o **Tickets**) se actualizan en directo.

En un teléfono, abra el menú con el icono **Menú** arriba a la izquierda.

### Grupos con pestañas

Algunas entradas agrupan varias páginas, p. ej. **Tienda** (Tiendas, Pagos,
Estadísticas de la tienda, Boletín), **Revendedores** (Revendedores, Informes de
revendedores) y **Mantenimiento** (Herramientas, Copias y actualizaciones). Un
clic abre la primera página. A las demás se llega con las pestañas de la parte
superior de la página.

### BETA y ALPHA

- **Beta**: funciona, pero aún no está del todo probado.
- **Alfa**: temprano, todavía cambia.

Las insignias se muestran junto a la entrada del menú.

### Búsqueda

En la parte superior de cada página está **Buscar…**, o pulse **Ctrl K**
(Mac: **⌘ K**). La búsqueda encuentra:

- **Páginas** del menú,
- **Acciones** como **Nueva línea**, **Nuevo canal** o
  **Cambiar tema claro / oscuro**,
- **Líneas** por nombre de usuario,
- **Canales** por nombre.

Use ↑ ↓ para elegir, ↵ para abrir y Esc para cerrar.

### Arriba a la derecha

- **Idioma**: Deutsch, English, Español, Français o Türkçe. La elección también
  se aplica a los correos que recibe del panel.
- **Tema**: **Claro**, **Oscuro** o **Sistema** (sigue a su dispositivo).
- **Reproductor web**: abre el reproductor web en una pestaña nueva.
- Su nombre: abre un menú con su cuenta (lleva a **Mi cuenta**) y
  **Cerrar sesión**.

Los revendedores también ven allí su saldo de créditos.

---

## 5. Roles: ¿quién ve qué?

### El equipo (panel de administración)

| Rol | Qué puede hacer |
|---|---|
| **Propietario** | todo, incluidas las cuentas de administrador. Solo el Propietario ve **Mantenimiento › Copias y actualizaciones** y cambia los códigos de acceso. Las demás cuentas del equipo que abren directamente la dirección de la página solo ven un aviso. |
| **Administrador** | todo, salvo las funciones del Propietario. Crea revendedores, pero no cuentas del equipo. |
| **Personal** | miembro del equipo con los permisos que usted elija por área (p. ej. soporte: solo líneas y solicitudes). |
| **Observador** | acceso de solo lectura, p. ej. para el personal de soporte. No ve contraseñas ni enlaces de lista. |

Para el **Personal** elige **Ninguno**, **Lectura** o **Edición** por área:

| Área | Abarca |
|---|---|
| **Líneas y paquetes** | Clientes, extensiones, datos de acceso |
| **Canales** | Canales, categorías, bouquets, proveedores, EPG |
| **Películas y series** | Bibliotecas, lista de deseos, descargas, canales 24/7 |
| **Solicitudes e informes** | Solicitudes de títulos e informes de problemas de clientes |
| **Conexiones en directo** | Quién ve qué; desconectar espectadores |
| **Servidores** | Balanceadores de carga, estado del sistema |
| **Revendedores** | Cuentas de revendedores y sus créditos |
| **Pagos** | Pedidos, paquetes de créditos, configuración de BTCPay; también abre las tiendas |
| **Tiendas** | Tiendas con sus páginas y dominios |
| **Ajustes** | Ajustes del panel, notificaciones, registros |
| **Registro de auditoría** | Quién cambió qué |

Todas las cuentas del equipo ven el panel principal y las estadísticas. Cada
uno puede editar su propia **Mi cuenta**. Cómo crear cuentas del equipo se
explica en el capítulo [Equipo y cuenta](/team-and-account) (en inglés).

### Los revendedores (panel de revendedores)

Todos los revendedores tienen el mismo rol. Lo que puede hacer un revendedor
viene de su **grupo de revendedores** (**Ajustes › Grupos de revendedores**).
Un panel nuevo trae tres grupos, que puede cambiar, eliminar o ampliar:

| Grupo | Ajuste inicial |
|---|---|
| **Master Reseller** | trata directamente con usted, puede crear cuentas en **Reseller**, marca y DNS propios, claves API. |
| **Reseller** | puede crear cuentas en **Subreseller**, marca y DNS propios, claves API. |
| **Subreseller** | vende líneas bajo la marca y el DNS de la cuenta superior, no crea cuentas. |

El árbol tiene cualquier profundidad. Un revendedor gestiona solo las cuentas
directamente debajo de él, ve todo su árbol y fija el precio en créditos de cada
paquete para las cuentas de debajo. Los revendedores siempre crean las líneas a
partir de un **paquete** (vea el capítulo [Packages](/packages), en inglés).

---

## 6. Preguntas frecuentes

**He olvidado la dirección del panel.**
La dirección contiene el código de acceso (`/<código>/login`). Pregunte al
Propietario de su panel. Los códigos están en **Ajustes › General**, en la
tarjeta **Códigos de acceso**; solo el Propietario puede cambiarlos.

**Al iniciar sesión aparece «Nombre de usuario o contraseña no válidos.»,
aunque todo es correcto.**
Compruebe que está en el panel correcto: las cuentas del equipo solo en el panel
de administración, los revendedores solo en el panel de revendedores. El mensaje
no distingue entre ambos a propósito.

**En la página de inicio de sesión no aparece «¿Olvidó su contraseña?».**
El envío de correo no está configurado. Alguien que pueda editar los ajustes lo
configura en **Ajustes › Correo**. Después aparece el enlace.

**He perdido el teléfono con mi aplicación de autenticación.**
Inicie sesión con un código de recuperación o una llave de acceso. Si no tiene
ninguno de los dos, el Propietario puede elegir **Restablecer 2FA** para su
cuenta en **Ajustes › Equipo**.

**Me falta una entrada del menú que aparece en este manual.**
Su rol o sus permisos no la cubren, el área no forma parte de su plan o (en el
panel de revendedores) su grupo de revendedores no la permite.
