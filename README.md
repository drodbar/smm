**English** | **[Español](README.es.md)**

# SMM - Secret Manager Manager

**SMM** is a Terminal User Interface (TUI) tool that allows you to efficiently and securely view, edit, and manage secrets in Google Cloud Secret Manager, AWS Secrets Manager or local files.

## Features

- **Intuitive navigation** with modern terminal interface
- **Secret editing** with your favorite editor
- **Version management** - view, restore, and create new versions
- **Advanced search** - search by name or content
- **Copy to clipboard** with a single command
- **Syntax highlighting** for multiple formats (JSON, Bash, INI, PHP)
- **Multi-project** - switch between projects, each backed by its own provider

## Installation

### Homebrew (Recommended)

```bash
brew tap fselich/tap
brew install smm
```

### Download Binary

Download the latest release for your platform from [GitHub Releases](https://github.com/fselich/smm/releases):

#### Linux x64
```bash
wget https://github.com/fselich/smm/releases/latest/download/smm-linux-amd64.tar.gz
tar -xzf smm-linux-amd64.tar.gz
chmod +x smm
sudo mv smm /usr/local/bin/  # Optional: install system-wide
```

#### Linux ARM64
```bash
wget https://github.com/fselich/smm/releases/latest/download/smm-linux-arm64.tar.gz
tar -xzf smm-linux-arm64.tar.gz
chmod +x smm
sudo mv smm /usr/local/bin/  # Optional: install system-wide
```

### From source

#### Prerequisites
- [Go](https://go.dev/doc/install) (version 1.24.4 or higher)
- [Git](https://git-scm.com/book/en/v2/Getting-Started)
- Credentials for your provider: [Google Cloud SDK](https://cloud.google.com/sdk/docs/install) (gcloud) for GCP, [AWS credentials](https://docs.aws.amazon.com/sdkref/latest/guide/access.html) for AWS

#### Clone repository and build
```bash
git clone git@github.com:fselich/smm.git
cd smm
go build -o smm cmd/main.go
```

## Usage

### Basic usage
```bash
./smm                    # Use default project
./smm -p PROJECT_ID      # Specify project
./smm -p "notes yaml ~/secrets.yaml"   # Add a project of another provider and open it
./smm -v                 # Show version information
```

## Keyboard Controls

### Navigation
| Key         | Action                                                     |
| ----------- | ---------------------------------------------------------- |
| `↑` `↓`     | Navigate list / Scroll in secret detail                   |
| `Tab`       | Switch focus between list and detail                      |
| `Shift + ←→`| Resize list view                                          |

### Search and Filtering
| Key         | Action                                                     |
| ----------- | ---------------------------------------------------------- |
| `/`         | Filter by secret name                                      |
| `Ctrl+F`    | Search in content of all secrets                          |

### Secret Management
| Key         | Action                                                     |
| ----------- | ---------------------------------------------------------- |
| `i`         | Show secret information (metadata, creation date, labels) |
| `c`         | Copy secret to clipboard                                   |
| `n`         | Create new version of secret                               |
| `v`         | Show/hide secret versions                                  |
| `r`         | Restore selected version                                   |
| `Ctrl+N`    | Create new secret                                          |
| `Ctrl+D`    | Delete secret/version                                      |

### System
| Key         | Action                                                     |
| ----------- | ---------------------------------------------------------- |
| `p`         | Switch project                                             |
| `Esc`       | Refresh / Cancel operation                                 |
| `Ctrl+C`    | Exit program                                               |

### Command line options

| Option            | Description                                    |
| ----------------- | ---------------------------------------------- |
| `-p PROJECT_ID`   | Load secrets from specified project           |
| `-v`              | Show version information                       |

## Authentication

SMM uses each provider's existing credentials. Make sure you're authenticated before using the tool.

### Google Cloud (`gcp`)

SMM uses existing `gcloud` authentication.

#### Check authentication

```bash
gcloud config list
```

The output should contain your account and project:

```bash
[core]
account = your@email.com
project = your-gcp-project
```

#### Check permissions

```bash
gcloud secrets list --project=your-gcp-project
```

If you have the necessary permissions, you'll see the project's secret list.

#### Required permissions

Your account needs the following IAM roles:
- `roles/secretmanager.viewer` - To list and read secrets
- `roles/secretmanager.secretVersionManager` - To create new versions

#### Authentication with gcloud
If you're not authenticated, you can do so with:
```bash
gcloud auth login
```

### AWS (`aws`)

SMM uses the AWS SDK default credential chain: environment variables, `~/.aws/credentials` and `~/.aws/config` (or the project's `profile`), SSO and instance roles.

#### Check authentication and permissions

```bash
aws sts get-caller-identity
aws secretsmanager list-secrets --region eu-west-1
```

#### Required permissions

- Read: `secretsmanager:ListSecrets`, `DescribeSecret`, `ListSecretVersionIds`, `GetSecretValue`
- Write: `secretsmanager:CreateSecret`, `PutSecretValue`, `DeleteSecret`
- `kms:Decrypt` (and `kms:GenerateDataKey` to write) for secrets encrypted with a customer managed KMS key

## Syntax Highlighting

SMM automatically detects content format and applies syntax highlighting for:

- **Bash/Env** - Environment variables
- **JSON** - Structured data  
- **INI** - Configuration files
- **PHP** - PHP code

## Configuration

The application stores its configuration in `~/.config/smm/config.yaml`. **The configuration file is created automatically if it doesn't exist** when you first run SMM.

Configuration structure:

```yaml
projects:                               # List of projects
  - id: "my-gcp-project-1"
    type: "gcp"                         # Provider: "gcp" (default), "aws", "yaml", "file" or "fake" (demo data)
  - id: "my-gcp-project-2"  
    type: "gcp"
  - id: "prod"                          # Display name
    type: "gcp"
    gcp:                                # Optional; project defaults to the id
      project: "my-gcp-project-prod"
  - id: "aws-prod"
    type: "aws"                         # AWS Secrets Manager
    aws:                                # Required; `aws: {}` is enough when region and credentials come from the environment (a bare `aws:` is rejected)
      region: "eu-west-1"               # Optional if AWS_REGION or the profile sets it
      profile: "prod"                   # Optional; defaults to the SDK credential chain
  - id: "local"
    type: "yaml"                        # Secrets kept in one YAML file
    yaml:
      path: "~/secrets.yaml"            # Required; created on first write
  - id: "env-files"
    type: "file"                        # Every matching file is a secret
    file:
      paths:                            # Required; at least one pattern
        - pattern: "/srv/services/*/"   # Directories to scan; * matches one level
          file_types: [".env", ".env.*"] # ".x" matches names ending in .x; others are globs
          name: "[.] fileName"          # Optional; [.] is the file's directory, [..] its parent
  - id: "demo"
    type: "fake"
selected: "my-gcp-project-1"            # Currently selected project
logPath: "/path/to/log/file"            # Log file path (optional)
```

**Notes:**
- Typing a new id in the project selector (`p` key) adds it as a `gcp` project; see [Adding projects](#adding-projects) for the other providers
- `aws` projects: deleting a secret schedules it with a 30-day recovery window, a single version cannot be destroyed, and changes made outside SMM can take up to 5 minutes to show in the list
- An unknown `type` or an invalid entry is reported as an error in the project selector
- The `selected` field remembers your last used project  
- `logPath` is optional - leave empty to disable logging

### Adding projects

The project selector (`p` key) and the `-p` option take either an id or `id type [settings]`:

| Input                                  | Result                                                        |
| -------------------------------------- | ------------------------------------------------------------- |
| `my-gcp-project`                       | Opens the project; a new id is added as `gcp`                 |
| `prod gcp my-gcp-project-prod`         | `gcp` project `prod` pointing at `my-gcp-project-prod`        |
| `aws-prod aws [region] [profile]`      | `aws` project; the region can be left out only if AWS_REGION or the profile sets it |
| `local yaml ~/secrets.yaml`            | `yaml` project stored in that file                            |
| `env-files file /srv/services/*/ .env` | `file` project: a directory pattern and one or more file types |
| `demo fake`                            | Demo data                                                     |

- Entries missing a required setting (the `yaml` path, the `file` pattern and file types) or with an unknown type are rejected with a message and nothing is saved
- An id that is already configured is only opened: `id type ...` for an existing id is rejected and its entry is never rewritten. Edit the config file to change a project or to use the options this form does not cover (several `file` patterns, `name`)
- Settings are separated by spaces, so the `file` pattern and file types cannot contain them; a `yaml` path can
- With `-p`, quote the whole value. A bare id passed with `-p` opens that project; an id that is not configured is opened as `gcp` without being saved

### YAML file provider (`yaml`)

A `yaml` project stores its secrets in a single YAML file: every top-level key is a secret and its value is the secret content.

```yaml
# ~/secrets.yaml
API_KEY: "sk-123"        # comments and key order are kept
TLS_CERT: |-
  -----BEGIN CERTIFICATE-----
  ...
```

- The file is stored **unencrypted**. It is created with `0600` permissions (its directory with `0700`) on the first write; a missing or empty file (or one holding only `---`, `~` or `null`) is an empty project
- Each secret has a single version (`current`): adding a version replaces the value, and deleting a secret is immediate and cannot be undone
- Values are always written as strings (`"0123"` stays `0123`); binary content is written as `!!binary`
- Comments and key order survive SMM's writes; blank lines and custom indentation do not
- Keys whose value is a list or a mapping are ignored and left untouched; duplicate keys or a file with several YAML documents are reported as errors
- The file is re-read on every operation and replaced atomically. If it changes while SMM is writing, the write is retried on top of the new content, but an editor that still holds an older copy will overwrite SMM's change when it saves (last writer wins)

### File provider (`file`)

A `file` project lists every file matched by its `paths` patterns as a secret, named after the file (or after `name`, e.g. `[billing] .env`).

- Files are read and written as-is and **unencrypted**; saving overwrites the file and first copies the old content to a `.smm-backups` folder next to it
- Each secret has a single version; deleting a secret deletes the file immediately
- New secrets are created in the directory of the first pattern, with the extension of its first file type

## Contributing

1. Fork the project
2. Create a feature branch (`git checkout -b feature/new-feature`)
3. Commit your changes (`git commit -am 'Add new feature'`)
4. Push to the branch (`git push origin feature/new-feature`)  
5. Open a Pull Request

## License

This project is licensed under the MIT License. See the [LICENSE](LICENSE) file for more details.
