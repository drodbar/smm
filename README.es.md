**[English](README.md)** | **Español**

# SMM - Secret Manager Manager

**SMM** es una herramienta de interfaz de terminal (TUI) que permite visualizar, editar y gestionar secretos de Google Cloud Secret Manager, AWS Secrets Manager o archivos locales de manera eficiente y segura.

## Características

- **Navegación intuitiva** con interfaz de terminal moderna
- **Edición de secretos** con tu editor favorito
- **Gestión de versiones** - visualiza, restaura y crea nuevas versiones
- **Búsqueda avanzada** - busca por nombre o contenido
- **Copia al portapapeles** con un solo comando
- **Syntax highlighting** para múltiples formatos (JSON, Bash, INI, PHP)
- **Multi-proyecto** - cambia entre proyectos, cada uno con su propio proveedor

## Instalación

### Homebrew (Recomendado)

```bash
brew tap fselich/tap
brew install smm
```

### Descargar Binario

Descarga la última versión para tu plataforma desde [GitHub Releases](https://github.com/fselich/smm/releases):

#### Linux x64
```bash
wget https://github.com/fselich/smm/releases/latest/download/smm-linux-amd64.tar.gz
tar -xzf smm-linux-amd64.tar.gz
chmod +x smm
sudo mv smm /usr/local/bin/  # Opcional: instalar en el sistema
```

#### Linux ARM64
```bash
wget https://github.com/fselich/smm/releases/latest/download/smm-linux-arm64.tar.gz
tar -xzf smm-linux-arm64.tar.gz
chmod +x smm
sudo mv smm /usr/local/bin/  # Opcional: instalar en el sistema
```

### Desde el código fuente

#### Requisitos previos
- [Go](https://go.dev/doc/install) (versión 1.24.4 o superior)
- [Git](https://git-scm.com/book/en/v2/Getting-Started)
- Credenciales de tu proveedor: [Google Cloud SDK](https://cloud.google.com/sdk/docs/install) (gcloud) para GCP, [credenciales de AWS](https://docs.aws.amazon.com/sdkref/latest/guide/access.html) para AWS

#### Clonar el repositorio y compilar
```bash
git clone git@github.com:fselich/smm.git
cd smm
go build -o smm cmd/main.go
```

## Uso

### Uso básico
```bash
./smm                    # Usar proyecto por defecto
./smm -p PROJECT_ID      # Especificar proyecto
./smm -p "notas yaml ~/secrets.yaml"   # Añadir un proyecto de otro proveedor y abrirlo
./smm -v                 # Mostrar información de la versión
```
## Controles de Teclado

### Navegación
| Tecla       | Acción                                                     |
| ----------- | ---------------------------------------------------------- |
| `↑` `↓`     | Navegar por la lista / Scroll en el detalle del secreto   |
| `Tab`       | Cambiar foco entre lista y detalle                        |
| `Shift + ←→`| Redimensionar la vista de la lista                        |

### Búsqueda y Filtrado
| Tecla       | Acción                                                     |
| ----------- | ---------------------------------------------------------- |
| `/`         | Filtrar por nombre de secreto                              |
| `Ctrl+F`    | Buscar en el contenido de todos los secretos              |

### Gestión de Secretos
| Tecla       | Acción                                                     |
| ----------- | ---------------------------------------------------------- |
| `i`         | Mostrar información del secreto (metadatos, fecha de creación, etiquetas) |
| `c`         | Copiar secreto al portapapeles                             |
| `n`         | Crear nueva versión del secreto                            |
| `v`         | Mostrar/ocultar versiones del secreto                      |
| `r`         | Restaurar versión seleccionada                             |
| `Ctrl+N`    | Crear nuevo secreto                                        |
| `Ctrl+D`    | Eliminar secreto/versión                                   |

### Sistema
| Tecla       | Acción                                                     |
| ----------- | ---------------------------------------------------------- |
| `p`         | Cambiar proyecto                                           |
| `Esc`       | Refrescar / Cancelar operación                             |
| `Ctrl+C`    | Salir del programa                                         |

### Opciones de línea de comandos

| Opción            | Descripción                                    |
| ----------------- | ---------------------------------------------- |
| `-p PROJECT_ID`   | Cargar secretos del proyecto especificado     |
| `-v`              | Mostrar información de la versión             |


## Autenticación

SMM utiliza las credenciales existentes de cada proveedor. Asegúrate de estar autenticado antes de usar la herramienta.

### Google Cloud (`gcp`)

SMM utiliza la autenticación existente de `gcloud`.

#### Verificar autenticación

```bash
gcloud config list
```

El resultado debe contener tu cuenta y proyecto:

```bash
[core]
account = tu@email.com
project = tu-proyecto-gcp
```

#### Verificar permisos

```bash
gcloud secrets list --project=tu-proyecto-gcp
```

Si tienes los permisos necesarios, verás la lista de secretos del proyecto.

#### Permisos requeridos

Tu cuenta necesita los siguientes roles de IAM:
- `roles/secretmanager.viewer` - Para listar y leer secretos
- `roles/secretmanager.secretVersionManager` - Para crear nuevas versiones

#### Autenticación con gcloud
Si no estás autenticado, puedes hacerlo con:
```bash
gcloud auth login
```

### AWS (`aws`)

SMM utiliza la cadena de credenciales por defecto del SDK de AWS: variables de entorno, `~/.aws/credentials` y `~/.aws/config` (o el `profile` del proyecto), SSO y roles de instancia.

#### Verificar autenticación y permisos

```bash
aws sts get-caller-identity
aws secretsmanager list-secrets --region eu-west-1
```

#### Permisos requeridos

- Lectura: `secretsmanager:ListSecrets`, `DescribeSecret`, `ListSecretVersionIds`, `GetSecretValue`
- Escritura: `secretsmanager:CreateSecret`, `PutSecretValue`, `DeleteSecret`
- `kms:Decrypt` (y `kms:GenerateDataKey` para escribir) en secretos cifrados con una clave KMS gestionada por el cliente

## Syntax Highlighting

SMM detecta automáticamente el formato del contenido y aplica coloreado de sintaxis para:

- **Bash/Env** - Variables de entorno
- **JSON** - Datos estructurados  
- **INI** - Archivos de configuración
- **PHP** - Código PHP

## Configuración

La aplicación almacena su configuración en `~/.config/smm/config.yaml`. **El archivo de configuración se crea automáticamente si no existe** cuando ejecutas SMM por primera vez.

Estructura de configuración:

```yaml
projects:                               # Lista de proyectos
  - id: "mi-proyecto-gcp-1"
    type: "gcp"                         # Proveedor: "gcp" (por defecto), "aws", "yaml", "file" o "fake" (datos de demo)
  - id: "mi-proyecto-gcp-2"
    type: "gcp"  
  - id: "prod"                          # Nombre visible
    type: "gcp"
    gcp:                                # Opcional; por defecto el proyecto es el id
      project: "mi-proyecto-gcp-prod"
  - id: "aws-prod"
    type: "aws"                         # AWS Secrets Manager
    aws:                                # Obligatorio; basta `aws: {}` si la región y las credenciales vienen del entorno (un `aws:` vacío se rechaza)
      region: "eu-west-1"               # Opcional si AWS_REGION o el perfil la definen
      profile: "prod"                   # Opcional; por defecto la cadena de credenciales del SDK
  - id: "local"
    type: "yaml"                        # Secretos guardados en un único archivo YAML
    yaml:
      path: "~/secrets.yaml"            # Obligatorio; se crea en la primera escritura
  - id: "env-files"
    type: "file"                        # Cada archivo que coincide es un secreto
    file:
      paths:                            # Obligatorio; al menos un patrón
        - pattern: "/srv/services/*/"   # Directorios a escanear; * coincide con un nivel
          file_types: [".env", ".env.*"] # ".x" coincide con nombres que acaban en .x; el resto son globs
          name: "[.] fileName"          # Opcional; [.] es el directorio del archivo, [..] su padre
  - id: "demo"
    type: "fake"
selected: "mi-proyecto-gcp-1"            # Proyecto actualmente seleccionado
logPath: "/ruta/al/archivo/log"          # Ruta del archivo de log (opcional)
```

**Notas:**
- Al escribir un id nuevo en el selector de proyecto (tecla `p`) se añade como proyecto `gcp`; consulta [Añadir proyectos](#añadir-proyectos) para los demás proveedores
- Proyectos `aws`: borrar un secreto lo programa con una ventana de recuperación de 30 días, no se puede destruir una versión individual, y los cambios hechos fuera de SMM pueden tardar hasta 5 minutos en aparecer en la lista
- Un `type` desconocido o una entrada inválida se muestra como error en el selector de proyecto
- El campo `selected` recuerda tu último proyecto usado
- `logPath` es opcional - déjalo vacío para deshabilitar el logging

### Añadir proyectos

El selector de proyecto (tecla `p`) y la opción `-p` aceptan un id o `id tipo [ajustes]`:

| Entrada                                | Resultado                                                              |
| -------------------------------------- | ---------------------------------------------------------------------- |
| `mi-proyecto-gcp`                      | Abre el proyecto; un id nuevo se añade como `gcp`                      |
| `prod gcp mi-proyecto-gcp-prod`        | Proyecto `gcp` `prod` que apunta a `mi-proyecto-gcp-prod`              |
| `aws-prod aws [región] [perfil]`       | Proyecto `aws`; la región solo se puede omitir si AWS_REGION o el perfil la definen |
| `local yaml ~/secrets.yaml`            | Proyecto `yaml` guardado en ese archivo                                |
| `env-files file /srv/services/*/ .env` | Proyecto `file`: un patrón de directorios y uno o más tipos de archivo |
| `demo fake`                            | Datos de demostración                                                  |

- Las entradas a las que les falta un ajuste obligatorio (la ruta de `yaml`, el patrón y los tipos de archivo de `file`) o con un tipo desconocido se rechazan con un mensaje y no se guarda nada
- Un id ya configurado solo se abre: `id tipo ...` con un id existente se rechaza y su entrada nunca se reescribe. Edita el archivo de configuración para cambiar un proyecto o usar las opciones que esta forma no cubre (varios patrones de `file`, `name`)
- Los ajustes se separan con espacios, así que el patrón y los tipos de archivo de `file` no pueden contenerlos; la ruta de `yaml` sí
- Con `-p`, pon todo el valor entre comillas. Un id suelto pasado con `-p` abre ese proyecto; un id que no está configurado se abre como `gcp` sin guardarse

### Proveedor de archivo YAML (`yaml`)

Un proyecto `yaml` guarda sus secretos en un único archivo YAML: cada clave de primer nivel es un secreto y su valor es el contenido del secreto.

```yaml
# ~/secrets.yaml
API_KEY: "sk-123"        # se conservan los comentarios y el orden de las claves
TLS_CERT: |-
  -----BEGIN CERTIFICATE-----
  ...
```

- El archivo se guarda **sin cifrar**. Se crea con permisos `0600` (su directorio con `0700`) en la primera escritura; si no existe, está vacío o solo contiene `---`, `~` o `null`, el proyecto está vacío
- Cada secreto tiene una única versión (`current`): añadir una versión reemplaza el valor, y borrar un secreto es inmediato e irreversible
- Los valores se escriben siempre como cadenas (`"0123"` sigue siendo `0123`); el contenido binario se escribe como `!!binary`
- Los comentarios y el orden de las claves sobreviven a las escrituras de SMM; las líneas en blanco y la indentación propia no
- Las claves cuyo valor es una lista o un mapa se ignoran y no se modifican; las claves duplicadas o un archivo con varios documentos YAML se muestran como error
- El archivo se relee en cada operación y se reemplaza de forma atómica. Si cambia mientras SMM escribe, la escritura se reintenta sobre el contenido nuevo, pero un editor que conserve una copia anterior sobrescribirá el cambio de SMM al guardar (gana el último que escribe)

### Proveedor de archivos (`file`)

Un proyecto `file` lista como secreto cada archivo que coincide con sus patrones `paths`, con el nombre del archivo (o según `name`, p. ej. `[billing] .env`).

- Los archivos se leen y escriben tal cual y **sin cifrar**; al guardar se sobrescribe el archivo, copiando antes el contenido anterior a una carpeta `.smm-backups` junto a él
- Cada secreto tiene una única versión; borrar un secreto borra el archivo inmediatamente
- Los secretos nuevos se crean en el directorio del primer patrón, con la extensión de su primer tipo de archivo

## Contribuir

1. Fork el proyecto
2. Crea una rama para tu feature (`git checkout -b feature/nueva-caracteristica`)
3. Commit tus cambios (`git commit -am 'Añadir nueva característica'`)
4. Push a la rama (`git push origin feature/nueva-caracteristica`)  
5. Abre un Pull Request

## Licencia

Este proyecto está bajo la licencia MIT. Ver el archivo [LICENSE](LICENSE) para más detalles.
