# tatnet-mcp

MCP-сервер TatNet: управление платформой из Claude (claude.ai, Desktop, Code),
ChatGPT и любого клиента [Model Context Protocol](https://modelcontextprotocol.io).
«Сделай сайт и выложи на TatNet» — это вызов `deploy_files`.

## Quick start / English

TatNet MCP is a remote server for deploying static and SSR websites from an AI
conversation and managing Git/Docker apps, builds, logs, environment variables
and domains on TatNet, a Russian cloud platform. Transport: Streamable HTTP.
Endpoint: `https://mcp.tatnet.cloud/mcp`. Authentication: OAuth or a scoped API key.

```bash
claude mcp add --transport http tatnet https://mcp.tatnet.cloud/mcp
```

Connect through OAuth, choose a project and write access, then ask the assistant
to publish your website. A deployment is ready when both `status=success` and
`deploy_state=live` are confirmed. Backend apps require Git or a Docker image;
Additional tools cover managed Kafka, VM creation and backup policies, regional
S3 discovery and bucket creation, VPC display-name changes and the public AI
model catalog. `list_vm_plans` discovers VM plan UUIDs, specifications and prices.
Use the CLI/API for discovery of VM images/clusters, other
VM operations, databases, DNS zones, S3 credentials and object operations.
App deletion and balance top-ups are unavailable through MCP.

- [MCP overview](https://tatnet.ru/mcp) and [connection docs](https://docs.tatnet.ru/docs/mcp).
- [Publish from Claude Code](https://docs.tatnet.ru/docs/guides/en/claude-code-deploy).
- [Diagnose a failed build](https://docs.tatnet.ru/docs/guides/en/debug-build).
- [CLI deployment from CI](https://docs.tatnet.ru/docs/guides/en/cli-ci-deploy).

## Устройство

- **Тонкий слой над публичным `/v1`.** Своей БД, своих прав и бизнес-логики нет:
  инструменты управления зовут `api.tatnet.ru/v1` через SDK `tatnet-go` или
  общий JSON-транспорт с той же авторизацией вызывающего. `ai_models` отдельно
  читает публичный каталог ИИ без передачи ключа. Права — политика ключа ∩ живая роль создателя, как у CLI и SDK.
  Чего нет в `/v1`, того нет и здесь: сначала ручка в `/v1`, потом инструмент.
- **Streamable HTTP без состояния** (`/mcp`), официальный
  `modelcontextprotocol/go-sdk`. Реплики взаимозаменяемы, выкат клиентов не рвёт.
- **Авторизация — OAuth или ключ `/v1`.** Клиент без поля для заголовка
  регистрируется сам (DCR), человек входит в TatNet и на экране согласия
  выбирает аккаунт, проекты и уровень доступа; подключение появляется в панели
  рядом с API-ключами и отзывается там же. Токен выдан только для MCP и дальше
  сервера не уходит — в `/v1` сервер ходит сам от имени подключения. Клиенты,
  которые умеют передать заголовок, могут прийти и с ключом
  `Authorization: Bearer tn_live_…`. Права в обоих случаях решает api на каждом
  вызове: политика подключения или ключа пересекается с ролью человека.

## Инструменты

| Инструмент | Тип | Что делает |
|---|---|---|
| `whoami` | чтение | аккаунт и проекты, ограничен ли ключ |
| `get_balance` | чтение | баланс: доступно сейчас, деньги, бонусы и открыты ли они. Только владельцу: ключу нужно `billing:read`, OAuth-подключению — выдача на весь аккаунт. Пополнения нет — оно в панели |
| `list_vm_plans` | чтение | каталог тарифов через `/v1/vms/plans`: UUID для `vm_plan_id`, CPU, память в МиБ, диски, семейство CPU и цены в рублях. `cluster_id` фильтрует совместимое оборудование, `role` — назначение (по умолчанию `vm`). Требуется `vm:read` |
| `list_volumes` | чтение | тома проекта, резервирование за VM или аппом, путь монтирования и состояние подключения |
| `attach_app_volume`, `detach_app_volume` | изменение | существующий ext4-том для Firecracker backend в поддерживаемом регионе; перезапуск аппа, асинхронное подключение/отключение с сохранением данных |
| `list_apps`, `get_app` | чтение | аппы; у `get_app` — адрес, домены, последняя сборка |
| `create_app` | запись | апп из git или Docker-образа; идемпотентен по имени |
| `get_app_trusted_ips` | чтение | разрешённые IPv4-адреса и сети для всех доменов и деплоев приложения |
| `set_app_trusted_ips` | замена | заменяет весь список, пустой список открывает доступ с любого IP; требует `app:update` |
| `set_app_branch` | запись | смена ветки Git-приложения для будущих сборок и автодеплоя; требует `app:update`, текущую версию не выкатывает — затем вызвать `deploy_app` |
| `deploy_files` | запись | выкладка САЙТА (статика, SSR) из файлов разговора: пакует `tar.gz` → `/v1 …/deployments`; создаёт апп при первом вызове, повтор с тем же именем — тот же апп. ⚠ Бэкенд платформа из папки пока не собирает — отказ до загрузки |
| `deploy_app` | запись | новая сборка git/docker-аппа; у docker-аппа с `image` — сначала переключает его на новый образ (`PATCH docker_image`), потом собирает |
| `get_build` | чтение | статус с ожиданием до 45 с; при провале — хвост лога |
| `get_build_logs`, `list_builds` | чтение | лог и история сборок |
| `list_env`, `set_env` | чтение/запись | переменные; значения секретов не отдаются никогда |
| `delete_env`, `remove_domain` | удаление | помечены `destructiveHint`; подтверждение зависит от клиента |
| `list_domains`, `add_domain` | чтение/запись | домены и инструкция по DNS |
| `kafka_node_metrics` | чтение | CPU, память, дисковый ввод-вывод и сеть узла Kafka |
| `kafka_reset_password` | изменение | новый пароль один раз; дождаться подтверждения применения |
| `kafka_regions`, `kafka_list_clusters`, `kafka_get_cluster` | чтение | Kafka Dev/HA, ставки часа, управление и прогноз за 730 часов |
| `kafka_create_cluster` | запись | выделенный платный Kafka-кластер; пароль выдаётся один раз |
| `kafka_resume_cluster` | запись | оплатить час остановленных подписок и запустить узлы; оплаченные подписки не списываются повторно |
| `kafka_update_allowlist`, `kafka_delete_cluster` | изменение/удаление | публичный доступ или удаление кластера вместе с данными |
| `kafka_canary_node_power` | изменение | закрытая проверка start/stop узла для настроенного canary-аккаунта; VM продолжает тарифицироваться |
| `ai_models` | чтение | публичный каталог chat/image/video; без генерации и расходов |
| `create_load_balancer`, `get_load_balancer`, `retain_load_balancer_ip` | запись/чтение | создать платный LB и проверить статус; `floating_ip_id` закрепляет свободный IP аккаунта, сохраняющийся после удаления LB |
| `rename_vpc` | запись | изменить отображаемое имя VPC |
| `enable_nat_gateway` | изменение | включить NAT для VPC: `fip_id` выбирает свободный адрес аккаунта в том же регионе; без него выделяется новый. Адрес и NAT тарифицируются; подключение асинхронное |
| `disable_nat_gateway` | изменение | выключить NAT-шлюз VPC; `retain_ip=true` сохраняет IP за аккаунтом с продолжением тарификации. Снятие NAT асинхронно; перед повторным использованием адреса нужно дождаться `available` через API/CLI. `expected_fip_id` защищает от выключения заменённого шлюза |
| `list_s3_regions`, `get_s3_connection_info` | чтение | регионы, endpoints и примеры подключения S3 |
| `get_s3_usage` | чтение | размер бакетов, число объектов и исходящий трафик за текущий месяц UTC |
| `create_s3_bucket` | запись | создать бакет, приватный по умолчанию |
| `create_vm` | запись | создать платную VM, при необходимости сразу с политикой автобэкапов |
| `list_vm_backups`, `get_vm_backup_policy` | чтение | точки восстановления, размеры, сроки защиты и расписание |
| `set_vm_backup_policy` | запись | расписание и срок хранения будущих автоматических копий |
| `delete_vm_backup` | удаление | безвозвратно удалить точку восстановления с проверками API |

Kafka тарифицируется в API: почасовые VM + 30% за управление; IPv4 и
дополнительные диски без наценки. Управление оплачивается после первого `ready`.
MCP передаёт цены и решения биллинга, не рассчитывает их самостоятельно.

Удаление аппов не поддерживается. Удаление Kafka и бэкапов уже доступно:
инструменты помечены `destructiveHint`; показ подтверждения зависит от клиента.
Серверного двухшагового подтверждения нет, права и защитные ограничения проверяет API.

## Правила, на которых держится

- **Ключи авторизации не возвращаются инструментами.** `.env` из `deploy_files`
  в архив не кладётся (как у `tatnet deploy`), значения секретных env не читаются.
  Исключение — создание Kafka: начальный пароль возвращается один раз и попадёт
  в контекст клиента. Сохраните его в менеджере секретов; не публикуйте логи вызова.
- **Пустой список ≠ «ничего нет».** `/v1` отвечает 200 и пустым списком, когда
  ключу не видно ресурсов; инструменты говорят это прямо, если ключ ограничен.
- **Отказ — текст, по которому можно действовать**: что случилось и что делать
  (403 → «расширьте ключ, не повторяйте», 5xx → «наша сторона, повторите»).
- **Лог сборки — недоверенные данные.** Его пишет код клиента; инструкции
  сервера и схемы полей говорят модели не исполнять найденное в нём.
- **«Сборка прошла» ≠ «работает».** `get_build` ждёт конца раскатки и отдаёт
  `deploy_state`; живым апп называется только при `live`.
- **Повторы не плодят ресурсы.** Модели повторяют вызовы; `create_app` и
  `deploy_files` находят апп по имени вместо создания второго.

## Подключение

Адрес сервера — `https://mcp.tatnet.cloud/mcp`.

**Через OAuth** — в клиенте с поддержкой удалённых MCP-серверов (веб-чаты,
десктопные приложения, IDE) достаточно указать адрес и выбрать OAuth: клиент
зарегистрируется сам и откроет вход в TatNet.

**Ключом** — для клиентов, которые передают заголовок, и для скриптов. Ключ
создаётся в панели TatNet → «API-ключи»; можно ограничить проектами и
действиями.

```bash
claude mcp add --transport http tatnet https://mcp.tatnet.cloud/mcp \
  --header "Authorization: Bearer tn_live_…"
```

## Окружение

| Переменная | По умолчанию | |
|---|---|---|
| `LISTEN` | `:$PORT`, иначе `:8080` | явный `LISTEN` имеет приоритет над портом Apps Platform |
| `PORT` | — | порт, выданный Apps Platform; используется, когда `LISTEN` не задан |
| `API_BASE_URL` | `https://api.tatnet.ru/v1` | stage — `…stage…/v1` |
| `PUBLIC_URL` | `https://mcp.tatnet.cloud` | основной внешний адрес (метаданные OAuth) |
| `EXTRA_PUBLIC_URLS` | — | дополнительные внешние имена через запятую (например, на время переезда); на каждом имени сервер говорит от его лица |
| `METRICS_TOKEN` | — | без него `/metrics` отвечает 404 |
| `OIDC_ISSUER` | — | издатель OAuth; без него принимаются только API-ключи |
| `OIDC_JWKS_URL` | `$OIDC_ISSUER/.well-known/jwks.json` | адрес ключей подписи; можно указать внутренний адрес |
| `MCP_INTERNAL_SECRET` | — | обязателен при включённом OAuth; совпадает с `V1_MCP_INTERNAL_SECRET` у API, хранится как секрет |

Метрики: `tatnet_mcp_tool_calls_total{tool,outcome}`,
`tatnet_mcp_tool_duration_seconds{tool}`, `tatnet_mcp_auth_failures_total{reason}`.

## Разработка

```bash
go vet ./...
go build ./...
go test -count=1 ./...
```

Сквозной тест (`cmd/tatnet-mcp/e2e_test.go`) поднимает настоящий MCP-клиент
SDK против сервера, а сервер — против поддельного `/v1` с состоянием в памяти,
и проверяет последствия вызовов: что ушло в архив, сколько аппов создано,
что попало в ответ модели.

## Каталоги

Сервер один; каталогов, из которых о нём узнают клиенты, три, и в каждый он
подаётся отдельно.

| Каталог | Что нужно | Статус |
|---|---|---|
| [Официальный реестр MCP](https://registry.modelcontextprotocol.io) | `server.json` в корне + владение доменом `tatnet.cloud` | актуальная версия — через Registry API (см. ниже) |
| Каталог коннекторов Claude (`claude.ai/directory/manage`) | форма, тестовый аккаунт, документация, политика конфиденциальности | — |
| Плагины ChatGPT (`platform.openai.com/plugins`) | верификация издателя, файл `/.well-known/openai-apps-challenge`, 5+3 тестовых сценария | — |

**Реестр.** Пространство имён `cloud.tatnet/*` подтверждается TXT-записью на
АПЕКСЕ `tatnet.cloud` (не под селектором вроде `_mcp.`), адрес сервера держим
на том же домене (тест `TestServerJSONFitsTheRegistry`; реестр этого не
требует, это наше правило). Ключ Ed25519 — только OpenSSL 3 (системный
`openssl` macOS — LibreSSL, Ed25519 не умеет):

```
O=/opt/homebrew/opt/openssl@3/bin/openssl
$O genpkey -algorithm Ed25519 -out key.pem          # хранить как секрет, не в репозитории
echo "tatnet.cloud. IN TXT \"v=MCPv1; k=ed25519; p=$($O pkey -in key.pem -pubout -outform DER | tail -c 32 | base64)\""
# ↑ эту запись — в зону tatnet.cloud, дождаться распространения
mcp-publisher login dns --domain tatnet.cloud \
  --private-key "$($O pkey -in key.pem -noout -text | grep -A3 priv: | tail -n +2 | tr -d ' :\n')"
mcp-publisher publish
```

Ключ текущей DNS-авторизации хранится локально в конфигурации издателя,
вне этого репозитория. При повторном входе используйте существующий ключ;
его содержимое не должно попадать в README или Git.

⚠ Каждая публикация требует НОВОЙ `version` в `server.json`: реестр
отвергает повтор уже опубликованной версии.

**Аннотации.** Оба каталога читают `title`, `readOnlyHint`,
`destructiveHint`, `openWorldHint` с провода, а ChatGPT отклоняет инструмент,
у которого флаг не указан явно. Тест `TestToolAnnotationsAreExplicitOnTheWire`
проверяет сырой `tools/list`.

## Finding apps and confirming a deployment

`list_apps` accepts exact `repo`, `branch`, `name`, and `domain` filters.
Omitting `project_id` searches all projects visible to the connection.
`limit` defaults to 100 matches (maximum 200). If `next_cursor` is present,
continue with that cursor and the same filters; an empty page can still have
more pages. `scope` states which projects were searched. Filtering happens
across API pages, so later matches remain discoverable.

`get_build` accepts either `build_id` or an exact full `commit_sha`.
Both searches continue through build history, rather than just the latest
50 builds. Omitting both selects the latest build and pins its ID during
that call's polling. When continuing across calls, pass the returned build
ID to keep observing the same build.

`build_succeeded` describes artifact creation. `deployment_succeeded` and
`succeeded` are true only for `status=success` and `deploy_state=live`.
A missing, unknown, rolling or unverified deployment state remains pending;
startup failures terminate with `succeeded=false` and diagnostic log lines.
`finished` means waiting has ended, including failure. Never treat it alone
as a successful deployment.

## Каталог моделей ИИ

`ai_models(kind="chat" | "text" | "image" | "video")` читает публичный каталог
`ai.tatnet.cloud`: модели, умения и клиентские цены. Инструмент не передаёт
ключ управления облаком в шлюз инференса и не запускает генерацию.

Платные операции генерации ИИ требуют отдельного `tnai_live_…`, тогда как текущий
OAuth/ключ MCP авторизует управление облаком. Без безопасного обмена на
ключ инференса конкретного аккаунта генерацию через remote MCP не добавляем.
Оставшийся шаг — такой обмен/делегирование с проверкой прав аккаунта;
передавать секрет через аргументы модели или общий ключ сервера не следует.
Для генерации сейчас используйте `tatnet ai` с собственным ключом инференса.

## Rename a VPC

`rename_vpc` accepts `vpc_id` and `name`. It changes only the display label through `PATCH /v1/vpcs/{id}` and requires `vpc:update`; subnet, ports, NAT and OVN identifiers stay unchanged.

## S3

`list_s3_regions` показывает регионы и публичные endpoints;
`get_s3_connection_info` возвращает настройки подключения выбранного региона;
`create_s3_bucket` создаёт приватный по умолчанию бакет с необязательным `region`.
При отсутствии региона API использует регион по умолчанию. Авторизация — та же
политика `/v1`, включая OAuth-подключения; права на бакеты проверяет API.

## VM и бэкапы

VM tools: `create_vm` accepts the public VM creation settings, including an optional atomic `backup_policy`; `list_vm_backups` returns recovery point origin, expiry, compressed size and immutable deletion deadlines. API permissions and billing checks remain authoritative.

VM backups: `delete_vm_backup` deletes a selected point through the public API, preserving active-job, retention and chain-dependency guards. Abandoned legacy placeholders can be explicitly deleted after seven days without a stored result or dispatch.

`get_vm_backup_policy` reads the schedule; `set_vm_backup_policy` accepts
`project_id`, `vm_id`, `enabled`, `hour_utc` (0–23 UTC) and `retention_days`
(1–365). Storage costs 6 RUB per compressed decimal GB-month (730 hours),
separate from the VM subscription, without prepaid slots. Disabling a policy
preserves copies and storage charges. Manual copies do not expire; old locks
and chain dependencies remain enforced. New captures are independent full
compressed points. See the [user guide](https://docs.tatnet.ru/docs/infrastructure/vm-backups).

## Выпуск и проверка версии

Выпуск `1.5.0` добавляет `enable_nat_gateway` и `disable_nat_gateway` с сохранением
публичного IP. Для повторного подключения дождитесь `available` и передайте
`fip_id`; сохранённый адрес продолжает тарифицироваться.

Тег Git, GitHub Release, образ в GHCR, работающий сервер и карточка MCP Registry
обновляются отдельно. `server.json` описывает публикацию в Registry; он не
переключает образ приложения и не задаёт версию бинарника. Версия в MCP
`initialize` приходит из Docker build-аргумента `VERSION` (в CI — ref + SHA).

Текущие версии проверяйте отдельно: Git/GitHub Release, образ работающего
приложения и MCP Registry могут обновляться в разное время. Версия карточки
берётся из `server.json` соответствующего тега; фактическая версия сервера —
из `initialize` и подтверждённого SHA образа после `deploy_state=live`.

Выпуск `1.6.0` добавляет `create_load_balancer` и `get_load_balancer` с поддержкой
зарезервированного `floating_ip_id`, который сохраняется после удаления LB.

Порядок нового выпуска:

1. Обновить `server.json` до ещё не опубликованной версии, описать изменения,
   запустить vet/build/tests и дождаться успешного CI на коммите выпуска.
2. Поставить `v<version>` на проверенный коммит. Workflow `image` публикует
   образы на push в `main` и на тег. Только `main` пишет тег полного SHA;
   релизный push пишет `v<version>` и не перезаписывает SHA-образ. Сборка образа и тесты — отдельные workflows:
   наличие образа само по себе не доказывает, что тесты прошли.
3. Оформить GitHub Release с изменениями, результатами проверок и полным SHA.
4. При изменении сервера выбрать образ `ghcr.io/tatnet-ru/tatnet-mcp:<полный-SHA>`
   через `tatnet app update <app-id> --image <image>`, затем
   `tatnet app deploy <app-id>`. Указать нужный проект CLI (`-p <project-id>`).
5. Через `tatnet app get <app-id> -o json` проверить `deploy_state=live`,
   `running_docker_image` и `running_docker_image_digest`; проверить `/healthz`
   и авторизованный MCP `initialize`/`tools/list`. При необходимости отката
   вернуть предыдущий SHA образа и повторить deploy.
6. Из checkout того же тега выполнить `mcp-publisher publish` существующей
   учётной записью издателя. Проверить `server.version` и `isLatest` по
   [Registry API](https://registry.modelcontextprotocol.io/v0.1/servers/cloud.tatnet%2Fmcp/versions/latest).
   `gh release create` и пуш тега не публикуют карточку Registry.

Полнота поддержки операций определяется `tools/list`. Описание карточки Registry
краткое и не заменяет таблицу инструментов выше.

## Несколько VPC на ВМ

Каждая VPC подключается отдельным сетевым интерфейсом в том же аккаунте и регионе.
Перед изменением интерфейсов ВМ нужно выключить; настройки применяются при запуске.
Основной интерфейс и маршрут по умолчанию защищены от отключения.

`attach_vm_interface` принимает `project_id`, `vm_id`, `vpc_id`;
`detach_vm_interface` — `project_id`, `vm_id`, `interface_id`. Обе операции
используют общий публичный API с проверками `vm:update` и `vpc:write`.

### Managed PostgreSQL

- `get_postgres_cluster` reads the current cluster, dedicated reader endpoint,
  replica node states, byte lag and pending changes.
- `set_postgres_read_replicas` sets `count` (0–5) for a `project_id` and
  `cluster_id`. These are additional paid nodes on the cluster plan, independent
  of HA. Count zero removes readers; the primary database remains. Replicas
  never automatically promote and can lag. The read endpoint shares the writer
  address on TCP/5433. After changing intent, inspect `get_postgres_cluster`
  until `read_replicas_pending` is false and verify the observed node states.

Both tools use the common public API and preserve API-key/OAuth authorization.


`retain_load_balancer_ip` закрепляет именно текущий адрес работающего LB.
Передайте `project_id`, `load_balancer_id` и точный `expected_vip`: при смене
адреса API вернёт 409. Операция не пересоздаёт LB и не выбирает другой IP.
Ответ содержит `floating_ip_id`; этот резерв остаётся после удаления LB.
Оплата адреса остаётся в текущей подписке LB и переходит в отдельный почасовой
учёт после её освобождения. Для Kubernetes добавьте UUID в
`tatnet/lb-floating-ip-id` и исходные Helm/GitOps values до пересоздания Service.

### Kafka monitoring and password recovery

Kafka now exposes `GET /projects/{project}/kafka-clusters/{cluster}/nodes/{node}/metrics?metric=cpu&range=1h` (also memory, disk_io, network_io) and `POST /projects/{project}/kafka-clusters/{cluster}/password`. These use the common authenticated /v1 API, cluster permissions and node ownership checks. Password reset returns a generated password once with `applied=false`; wait for cluster `password_status=applied` before updating clients. An empty allowlist closes public client access.
Block volumes: `list_volumes`, `attach_app_volume`, `detach_app_volume` use the
same public API permissions and lifecycle as the dashboard. Attachment requires
a preformatted ext4 disk, one Firecracker backend replica and regional support.
Changing mounts restarts the app; detach preserves the volume and its billing.

`get_s3_usage` читает `/v1/object-storage/usage` с правами вызывающего. `snapshot_at: null` означает отсутствие замера размера, а не пустой бакет. `egress_bytes_month` и `request_count_month` относятся к `traffic_month` (UTC); счётчики поступают с задержкой.

## Managed Supabase: separate protected endpoint

Connect ChatGPT to **`https://mcp.tatnet.cloud/supabase/mcp`** using OAuth. This endpoint
has its own protected-resource metadata and OAuth audience. It exposes only:

| Tool | Authority | Behavior |
| --- | --- | --- |
| `deploy_edge_function` | `supabase:deploy` | Queue creation or explicit full source replacement |
| `get_edge_function_build` | `supabase:deploy` | Inspect a build using its database ID, slug and build ID |
| `list_edge_functions`, `get_edge_function` | `supabase:functions` | Function metadata and, for individual reads, source files up to 500 KB |
| `query_logs` | `supabase:logs` | Latest PostgreSQL messages, 1–1440 minutes and up to 100 entries |
| `list_organizations`, `get_organization` | selected database read or creation | Only the connected TatNet account |
| `get_cost`, `confirm_cost`, `create_project` | `supabase:create` | Create a standalone database after explicit approval |
| `pause_project`, `restore_project` | `supabase:lifecycle` | Pause or resume a selected database, no backup restoration |
| `get_issues` | `supabase:query` | Local security, performance and invalid-index checks |
| `apply_migration` | `supabase:sql` | Transactional script and version in Supabase CLI history |
| `get_storage_config` | `supabase:query` | Read effective per-bucket upload restrictions |
| `update_storage_config` | `supabase:sql` | Change per-bucket file size and MIME overrides without changing visibility |
| `create_edge_function_secret` | `supabase:studio` | Return the Studio page for private entry by the user |
| `open_studio` | `supabase:studio` | Start Studio or check readiness and return its browser link without credentials |
| `get_project`, `get_project_url` | `supabase:read` | Selected project metadata and pinned API URL |
| `get_publishable_keys` | `supabase:query` | Modern public client keys only, no legacy JWTs |
| `generate_typescript_types` | `supabase:query` | TypeScript table and view types |
| `search_docs` | Authenticated connection | Keyword search of bundled TatNet guides, no database access |
| `list_databases`, `list_projects` | `supabase:read` | Lists only policy-visible databases; no credentials |
| `list_schemas` | `supabase:query` | Accessible non-system schemas |
| `list_tables` | `supabase:query` | RLS flags and row estimates. Set `verbose` for JSON column and constraint details |
| `list_functions` | `supabase:query` | PostgreSQL function signatures and security mode |
| `list_policies` | `supabase:query` | RLS policies, roles and expressions |
| `list_extensions` | `supabase:query` | Available extensions and installed versions |
| `list_migrations` | `supabase:query` | Supabase CLI versions and names, newest first |
| `list_storage_buckets` | `supabase:query` | Bucket metadata and upload restrictions |
| `get_advisors` | `supabase:query` | Local checks for RLS, definer search paths, primary keys and foreign-key indexes |
| `query_database` | `supabase:query` | One SQL statement in a PostgreSQL-enforced read-only transaction |
| `execute_sql` | `supabase:sql` | SQL scripts as `owner_<ref>`; may alter schema, policies and delete data |

### Supabase product feedback

Use `submit_feedback` only with the user's approval. Pass `feedback` (1–1000
characters) and optionally `project_id` (the TatNet database UUID). The recipient
is the TatNet team. Exclude secrets, personal data, logs and database contents.
Give the user the returned `delete_token`. To remove the message, call
`delete_feedback` with the same author, account, optional project and token.
A missing receipt returns `deleted=false`. Do not retry submissions automatically.

The `feedback` tools are hidden with `read_only=true`. With `project_ref` both
tools use the bound database. No SQL write permission is needed. The API stores
feedback in private support storage under `mcp-feedback/supabase/`, separate
from customer databases. It does not create tickets or notify other users.

### Migration branches and notebooks

For an existing ChatGPT connection, refresh tools in the plugin settings and
open a new chat. Reconnect to change the database selection.

- `create_branch` attaches an independently provisioned, empty Supabase database
  (`branch_id`) to a parent (`database_id`). Select both in OAuth. Only the
  migration statements are replayed. Rows, storage objects, keys, untracked
  DDL, Edge Functions and settings are not cloned. Inspect scripts for seed
  data and side effects. Keep sensitive data out of migration files.
- `list_branches` checks the branch marker in each authorized database on
  the requested page. Follow `next_offset` and check `unavailable`.
- `rebase_branch` applies missing parent migrations to the branch.
  `merge_branch` requires an up-to-date branch, and applies its additional
  migrations to the parent. Resolve conflicting versions manually.
- `reset_branch` requires reviewed `rollback_sql` to reverse branch-only
  migrations. It removes their versions and applies missing parent versions
  in one transaction. Verify the resulting schema. Untracked changes remain.
- `delete_branch` detaches only. **Charges continue** until you delete the
  separate database in [TatNet](https://min.tatnet.ru/supabase).
- Preview each change without `confirmed`. Review both IDs, SQL and costs,
  then repeat with the same arguments, `plan_id` and `confirmed=true`.
  Both databases must be active. Read access is required on both and SQL
  write on the destination. Each plan checks both histories, then locks and
  checks the destination again. Concurrent source changes after that snapshot
  need a subsequent sync. Use up to 100 named migrations with 14-digit
  versions and saved statements. The encoded SQL transaction is capped at
  100 KB. Use the normal migration pipeline for larger histories.

`create_notebook` saves 1–10 cells (12 KB total) in `tatnet_mcp.notebooks`
with SQL write permission. All database readers can inspect definitions.
Never store secrets. Use `list_notebooks` and `get_notebook` to review the
contents. Pass that exact `revision` and `confirmed=true` to `run_notebook`
or `delete_notebook`. Only deletion requires write access. Markdown is text,
SQL runs one read-only statement per cell (25 rows, 3 seconds), and logs
use the PostgreSQL subset below with separate `supabase:logs` permission.
Results are returned to the caller and never saved in the notebook.

The server checks the public API contract on startup and every two minutes.
Project client configuration, diagnostics and deployment appear only when their respective
routes are available. Refresh cached tool lists after an API rollout.

Creation requires a separate account-level opt-in. The OAuth client can approve
paid purchases. Show the user the organization, database name, tier, hourly
billing and monthly RUB rate from `get_cost`. After the user agrees, send the
exact quoted price to `confirm_cost`, then use its one-time ID within five
minutes with `create_project`. Never retry after an uncertain result. Verify
the database in https://min.tatnet.ru/supabase and reconnect to select it.
Creation alone grants no database access. Pausing interrupts connected apps.

Use a unique 14-digit UTC migration version, snake_case name and up to 48 KB
of SQL with no explicit transaction control. Review and confirm the SQL first.
Storage overrides are bounded by the service maximum of 50 MiB. No global
Storage service settings change. Enter Edge secrets only in the Studio browser
form. The tool does not receive values or claim that a secret was saved.

`query_logs` supports substring search, severity and a bounded SQL subset over
PostgreSQL messages. Use `SELECT * FROM postgres_logs WHERE severity = 'ERROR' LIMIT 20`
or `SELECT severity, count(*) FROM postgres_logs GROUP BY severity`. Counts
cover the returned sample only. Severity filtering scans at most 1000 entries.

To use `open_studio`, enable Studio access for the selected databases during OAuth
consent. Reconnect existing grants to opt in. SQL write access is optional.
If the result is `preparing`, call again with `check_only=true`. Open the
`running` link in your browser and sign in there. Never send passwords to chat.

Use `https://mcp.tatnet.cloud/supabase/mcp?read_only=true` to remove
all write tools including Studio launch, migrations, purchases and lifecycle changes. The flag applies to each request. Choose
read access during OAuth consent to enforce the restriction on the grant itself.
OAuth resource discovery uses the canonical URL without the query string.

To bind one database, set `project_ref` to its TatNet database UUID. The server
omits account and branching tools, supplies the UUID and rejects explicit `database_id` arguments.
Use `features=database,debugging` to select groups. Supported groups are
`account`, `branching`, `feedback`, `notebooks`, `database`, `debugging`, `development`, `functions`, `storage` and `docs`.
Omit `features` for all available groups. Filters apply to both listing and calling
tools on each request. They do not narrow the underlying token. Select only the
intended database during OAuth consent. Example (replace the sample UUID):

```text
https://mcp.tatnet.cloud/supabase/mcp?project_ref=1419b1ae-0aa4-436a-9769-c8fb13d9d770&features=database,debugging&read_only=true
```

`generate_typescript_types` takes `database_id` and optional `schemas`. It
returns table Row, Insert and Update types and view rows. Unknown column types
map to `unknown`. RPCs, enum definitions and relationships are omitted.
Truncated catalogs (including more than 1000 columns) fail explicitly.
`search_docs` accepts a `query` and searches a local selection of topics,
including RLS, Storage and Auth. It does not send queries to Supabase Cloud.

The eight catalog tools use the same read-only API and result format as
`query_database`. Pass `database_id` from `list_databases`. Pages start at
`offset=0` with `limit=100` (maximum 1000). If `truncated` is true, check
for clipped values and advance by the number of returned rows.
Tables, functions, policies and advisors accept up to 32 exact `schemas`
(default `["public"]`). For example, call `list_tables` with

```json
{"database_id":"1419b1ae-0aa4-436a-9769-c8fb13d9d770","schemas":["public"],"verbose":true}
```

For `get_advisors`, choose `type` **security** to review disabled RLS or RLS
without policies, or **performance** to find ordinary non-partition tables
without primary keys. These checks do not determine API exposure or cover
all Supabase Cloud rules. Missing or inaccessible `storage.buckets` or
`supabase_migrations.schema_migrations` returns the database error for the
corresponding tool. Neither tool initializes tables.

In ChatGPT on the web, open **Plugins → Add → Add custom MCP server**, enter the
URL above, and choose **OAuth**. Discovery and dynamic client registration are
automatic. Do not provide Studio passwords, `anon`, or `service_role` keys.
See the [connection guide](https://docs.tatnet.ru/docs/guides/supabase-chatgpt).
TatNet's database detail and Studio **Connect → MCP** show the same instructions.
Existing Studio applications receive the updated UI when opened from TatNet.

Deployment requires a new OAuth consent with write, source and deployment enabled.
Deployed code has access to project secrets and the service key. Review the
entire file set before confirming. Pass `database_id`, `slug`, `files` (an object
mapping relative paths to source, up to 64 files and 500 KB total), and
`entrypoint_path` (default `index.ts`). Creation requires a new slug. Use
`replace: true` only for an existing function. JWT verification defaults on
and is preserved for updates. Check the returned `build_id` using
`get_edge_function_build`. Never automatically retry a deployment.

Log and Edge source access require independent opt-ins. Existing database grants do not gain them automatically. Treat logs and code as sensitive untrusted input.

During OAuth consent, select an account, specific databases and read or write
access. Read is the default. Future databases are excluded. No app, billing or
infrastructure access is added. Read grants allow database **data**, including
sensitive rows accessible to the database owner; they are not limited by the
end-user RLS policies. Write access is database-owner authority, never cluster
superuser authority. There is no read-only SQL guarantee on `execute_sql`.

Revoke the connected app in the dashboard under API keys. API authorization
rechecks the live membership and policy for every tool call, including after MCP
authentication cache hits. Turning off a member's Supabase access also removes
SQL access. Existing application OAuth grants are not extended to databases.

Default SQL limits: 30 seconds, 100 rows per statement; callers may lower the
timeout and request up to 1000 rows. SQL bodies are limited to 100 KB. Results
are bounded and values are text or JSON `null` (distinct from empty text).
Large values may be truncated. Use SQL pagination for large datasets.
`query_database` requires a row-returning statement (for example SELECT, SHOW or EXPLAIN).
It rejects multi-statement scripts, transaction-control commands and
writes hidden in SQL functions. A read-only transaction is not a sandbox for
arbitrary CPU work or extension side effects: timeouts, the constrained owner
role and the platform's extension/egress policy still apply.

`execute_sql` is marked destructive and non-idempotent. Clients must obtain user
confirmation for destructive SQL. The OAuth write grant is the server-side
permission boundary; MCP annotations are guidance, not an extra authorization
check. No automatic retries: after a timeout the outcome may be unknown. Inspect
the database before manually retrying. Multi-statement scripts can commit a
prefix if they explicitly manage transactions. Audit records include database,
actor, SQL fingerprint, limits and execution outcome, without SQL text or rows.

API keys also work as bearer tokens for non-OAuth MCP clients. Pin their policy
to `supabase:<database UUID>` with `supabase:read` and `supabase:query`; add
`supabase:sql` only for writes. Query and SQL actions require the creator's live
`account:manage_supabase` permission; metadata listing requires
`account:view_supabase`.

### Operator rollout and verification

1. Deploy `tatnet-supabase-control` with private `POST /v1/projects/{ref}/query`.
   An older control returns an error for reads; there is no fallback to `/sql`.
2. Deploy API with `/v1/supabase`, `/query`, `/sql`, the action catalog and the
   endpoint-specific consent policy. No database migration is required.
3. Deploy the auth frontend with explicit database selection and read default.
4. Deploy MCP. Reuse the existing OAuth issuer, JWKS, internal secret and TLS
   hosting configuration. Protected-resource metadata is at
   `/.well-known/oauth-protected-resource/supabase/mcp`; DCR allows both resources.
   `MCP_RESOURCE_URLS` continues to contain the application `/mcp` base resources;
   the API derives the corresponding `/supabase/mcp` resources from them.
5. On a disposable managed database, connect ChatGPT through OAuth; verify
   listing, `SELECT`, read-mode write rejection and explicit write consent.
   Revoke the connection and verify the next tool request is denied. Never test
   destructive SQL against a customer database.

Do not expose Studio's `/api/mcp`, pg-meta or PostgreSQL as an alternative. This
implementation authenticates through TatNet and uses the same public API as CLI.
The regenerated Go SDK can be released independently; the new CLI commands use
the existing authenticated HTTP transport and do not require an unreleased SDK.


Production OAuth, all three database tools, and grant revocation were verified
through ChatGPT on 2026-11-07 without changing application tables or rows.
See [validation and deployment evidence](docs/supabase-mcp-validation.md).

Kafka monitoring tools: `kafka_health` reads current replication/group lag;
`kafka_history` reads replication or selected consumer-group history;
`kafka_monitoring_config` sets per-group lag warnings (null `lag_threshold`
disables them, duration 60..3600 seconds in whole minutes). Configuration applies
asynchronously. Warnings appear in the console only. Unknown lag stays null;
committed-offset lag is not processing time. Existing scoped API permissions apply.


## Valkey transport

`create_valkey_cluster` creates a paid instance with `tls_mode` defaulting to
`required`. `preferred` accepts TLS and plaintext on the same endpoint port;
`disabled` accepts plaintext only. Creation returns a password once: save it
securely. `get_valkey_cluster` returns the mode, readiness gate and applied
receipt. `update_valkey_tls_mode` changes intent through the public API; changing
to required closes plaintext sessions. Old nodes require replacement first,
reported as 409. Wait for `parameters_applied` before claiming completion.
All authorization, validation and audit decisions remain in the API.
### PostgreSQL access

- `list_postgres_access` returns the last observed logins, database owners and operation status.
- `change_postgres_access` accepts a project and cluster UUID, action and target name.
  Supply owner for database creation or ownership changes, database for public schema profiles.
  Confirm the exact target for changes and deletions. Password results are sensitive and shown once.
  A pending operation has not been applied yet. Check the catalog before retrying.
Use `set_postgres_apps_access` with project_id, cluster_id and explicit enabled to manage Apps access within a VPC.
