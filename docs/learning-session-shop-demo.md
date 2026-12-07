# Навчальна сесія: демо shop

Як спрацював локальний прогін на `kind-alwayson-learn`, namespace `shop`. UI агента: `http://127.0.0.1:18114/`. Демо X-Ray: `http://127.0.0.1:18087/`.

Перша частина нижче описує зрив `shop-frontend` і ручну подію `LearnDecision`. Друге демо, зрив `shop-backend` о 13:39, записане в кінці файлу. Номери `iss-1`…`iss-4` у тій частині належать процесу, перезапущеному о 13:15 (PID 28198). Таблиця номерів на початку належить попереднім процесам.

## Агент не є подом

`./bin/alwayson` це звичайний процес на Mac. Усередині kind живуть лише робочі поди. На перевірці 2026-12-06 ввечері в namespace `shop` були `shop-frontend-0`, `shop-backend-0` і `shop-postgres-0`, усі Running. У namespace `alwayson-learn` подів не було.

Демо-агент у той момент був PID `28198`, прапорець `--namespace shop`, UI на `http://127.0.0.1:18114`. Поруч працював другий такий самий бінарник, PID `22739`, порт `18110`, namespace `alwayson-learn`. Shop-події йому не потрапляють. Поточний контекст kubectl лишався `docker-desktop`. Прапорець `--context kind-alwayson-learn` читає цей контекст з локального kubeconfig і не перемикає його.

Watch не йде через Kubernetes MCP. Процес сам тримає довге з’єднання з API-сервером усередині вузла kind і дивиться лише `events.k8s.io/v1` у своєму namespace. Kubelet пише Warning в API, watch доставляє її процесу. Далі все відбувається на ноутбуці:

1. Подія проходить dedup.
2. Ім’я пода шукається в каталозі X-Ray. X-Ray теж локальний процес. Увечері 2026-12-06 на `127.0.0.1:18087` слухав `./bin/xray-v2.12.0 graph serve-snapshots`, каталог демо-карт. Окремий `xray-v2.12.0` слухав `127.0.0.1:18086`.
3. Blast із каталогу дає стартову severity. У `gemini-decision-1` blast не відправляється.
4. Issue живе в пам’яті цього процесу. В etcd його немає. Після рестарту номери починаються знову.
5. Для нового issue один виклик `gemini-decision-1`.
6. Той самий процес віддає сторінку UI.

Чат із кластером, коли MCP піднятий, ходить окремо через локальний `kubernetes-mcp-server`. Це не шлях, яким приходять події.

```mermaid
flowchart LR
  subgraph mac [Mac, звичайні процеси]
    AG["alwayson :18114"]
    XR["X-Ray :18087"]
    UI["браузер :18114"]
  end
  subgraph kind [kind alwayson-learn]
    API["Kubernetes API"]
    FE["pod shop-frontend-0"]
    BE["pod shop-backend-0"]
    PG["pod shop-postgres-0"]
  end
  FE -->|"kubelet пише Warning"| API
  BE --> API
  PG --> API
  API -->|"watch events.k8s.io"| AG
  AG -->|"lookup і remember"| XR
  UI --> AG
```

## Номери issue

Номер `iss-1` живе лише в пам’яті одного процесу. Каталог, severity і reason від номера не залежать. Перший процес побачив спочатку `Unhealthy`, тому в нього `iss-1` був readiness, а `iss-2` був зрив pull. Той процес зупинили. Поточний процес прочитав ті самі події з API в іншому порядку.

| Екран | `Failed` (pull / ErrImagePull / ImagePullBackOff) | `Unhealthy` (readiness) |
|---|---|---|
| Перший процес | `iss-2`, виклик `gemini-decision-1` завершився `stale` | `iss-1`, вердикт `warning` застосовано |
| Поточний процес | `iss-1`, вердикт не застосовано | `iss-2`, вердикт не застосовано |

Обидва лишаються `warning`: у каталозі `shop-frontend-0` має blast `0.30`, поріг warning `0.2`, поріг critical `0.5`.

`gemini-decision-1` викликається один раз, у момент створення issue. Наступна подія з тим самим reason, Pod і сервісом лише дописує occurrence. Якщо вона приходить, поки HTTP-виклик ще йде, generation змінюється, результат позначається `stale` і другий раз модель не питається. Зміна образу якраз дає кілька `Failed` за одну секунду, тому вердикт на pull часто не застосовується.

## Хто з ким говорить

```mermaid
flowchart LR
  FE["shop-frontend-0<br/>nginx, HTTP proxy"]
  BE["shop-backend-0<br/>nginx"]
  PG["shop-postgres-0<br/>postgres"]
  FE -->|"кожен запит"| BE
  BE -->|"лише старт: pg_isready"| PG

  KL["kubelet"]
  AO["alwayson :18114<br/>namespace shop"]
  XR["X-Ray :18087<br/>catalog + session"]
  EM["llama-server :18091<br/>nomic-embed-text"]
  D1["gemini-decision-1"]
  RF["reflection<br/>gemini-3-flash-preview"]
  CH["chat<br/>gemini-3-flash-preview"]
  K8["Kubernetes MCP :18097"]

  KL -->|"events.k8s.io Warning"| AO
  AO -->|"get_graph_node"| XR
  AO -->|"remember"| XR
  XR -->|"вектор запиту"| EM
  AO --> D1
  AO --> RF
  RF --> XR
  CH --> K8
  CH --> AO
```

## Що викликалось на зриві образу

```mermaid
sequenceDiagram
  participant Kubectl
  participant Kubelet
  participant Agent as alwayson :18114
  participant XRay as X-Ray :18087
  participant Decision as gemini-decision-1
  participant Reflect as reflection
  participant Chat
  participant K8s as Kubernetes MCP

  Kubectl->>Kubelet: image example.invalid/shop-frontend:missing
  Kubelet->>Agent: Warning Unhealthy, Pod shop-frontend-0
  Kubelet->>Agent: Warning Failed, ErrImagePull, ImagePullBackOff
  Agent->>XRay: get_graph_node shop-frontend-0
  XRay-->>Agent: tier 3, blast 0.30, calls shop-backend-0
  Agent->>XRay: remember факти подій у session
  Agent->>Decision: issue reason Unhealthy
  Decision-->>Agent: verdict warning, застосовано на першому процесі
  Agent->>Decision: issue reason Failed
  Decision-->>Agent: stale, severity лишається warning
  Agent->>Reflect: scheduled, 2 open issues
  Reflect-->>Agent: reviewed, 3 записи в пам'ять
  Agent->>Reflect: issue_change
  Reflect-->>Agent: reviewed, 0 нових записів
  Chat->>K8s: resources_list + events_list
  K8s-->>Chat: image missing і тексти Warning
  Kubectl->>Kubelet: nginx:1.27-alpine, потім delete pod
  Kubelet-->>Agent: Pod Ready, обидва issue лишаються open
```

Blast у виклик `gemini-decision-1` не входить. Ім’я вузла: `catalog//catalog.catalog.json::shop-frontend-0`. Нотатки лягли в демо-карту `session` на порту `18087`.

## Подивитись зміну образу

Відкрийте `http://127.0.0.1:18114/#issues`. Поточний `iss-1` уже є для `Failed`, тому новий зрив pull допише occurrence і не викличе `gemini-decision-1` знову.

Зламати:

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-frontend \
  shop-frontend=example.invalid/shop-frontend:missing
```

Pod лишається `shop-frontend-0`. У логах агента з’являться нові `Failed`.

Повернути `nginx:1.27-alpine`. На цьому кластері шаблон оновлюється, а старий под інколи лишається на зламаному образі, тому його треба видалити. StatefulSet створює той самий ordinal знову.

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-frontend shop-frontend=nginx:1.27-alpine
kubectl --context kind-alwayson-learn -n shop delete pod shop-frontend-0
kubectl --context kind-alwayson-learn -n shop rollout status \
  statefulset/shop-frontend --timeout=180s
```

Issue самі не закриваються, коли под стає Ready.

## Один виклик gemini-decision-1, який встигає застосуватись

Потрібна одна Warning і жодна друга подія з тим самим reason, поки відповідь не повернулась. `shop-backend-0` ще не має відкритого issue, blast `0.45` теж відкриває warning. Цей об’єкт створюється вручну, це не подія kubelet.

```bash
kubectl --context kind-alwayson-learn -n shop apply -f - <<'EOF'
apiVersion: events.k8s.io/v1
kind: Event
metadata:
  name: shop-decision-once
  namespace: shop
eventTime: "2026-12-06T18:00:00.000000Z"
reportingController: alwayson-learn.demo
reportingInstance: demo
action: Observe
reason: LearnDecision
note: one warning so gemini-decision-1 can finish
type: Warning
regarding:
  apiVersion: v1
  kind: Pod
  name: shop-backend-0
  namespace: shop
series:
  count: 2
  lastObservedTime: "2026-12-06T18:00:00.000000Z"
EOF
```

На сторінці Issues з’явиться новий issue для `shop-backend-0`, reason `LearnDecision`. У картці рішення має бути стан applied і вердикт моделі. Зачекайте секунду і не створюйте другу подію з цим reason.

Прибрати симуляцію:

```bash
kubectl --context kind-alwayson-learn -n shop delete event.events.k8s.io shop-decision-once
```

Видалення події не закриває issue в пам’яті процесу.

## Друге демо: зрив shop-backend

Дата: 2026-12-06, 13:39–13:40 за місцевим часом (`-06:00`). Процес `28198` на `127.0.0.1:18114` уже працював і дивився namespace `shop`. Embedder `nomic-embed-text` слухав `127.0.0.1:18091`, тож факти і нотатки issue записались у демо-карту `session`. Kubernetes MCP і GitHub MCP не слухали. Чат у цьому прогоні не викликався.

Образ:

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-backend \
  shop-backend=example.invalid/shop-backend:missing
```

Після спостереження шаблон повернули на `nginx:1.27-alpine` і видалили `shop-backend-0`. На момент перевірки всі три поди були Ready: frontend і backend на `nginx:1.27-alpine`, postgres на `postgres:16-alpine`. Чотири issue лишились open.

### Що видно на Issues

| Issue | Сервіс | Reason | Події | Старт | Після рішення |
|---|---|---|---|---|---|
| `iss-1` | `shop-frontend-0` | `Unhealthy` | 2 | `warning`, blast `0.30` | `critical`, applied ще на рестарті; `502` лише дописався |
| `iss-2` | `shop-frontend-0` | `Failed` | 3 | `warning` | рішення немає: пачка з рестарту була `stale` ще до HTTP |
| `iss-3` | `shop-backend-0` | `Failed` | 3 | `warning`, blast `0.45` | виклик був, результат `stale`, severity лишилась `warning` |
| `iss-4` | `shop-backend-0` | `Unhealthy` | 1 | `warning`, blast `0.45` | `critical`, applied, probability `0.55` |

`iss-3` і `iss-4` це нове демо. `iss-1` і `iss-2` вже існували. Другий `Unhealthy` на frontend з’явився через це демо: nginx frontend проксує HTTP на backend, і поки новий под backend не слухав порт 80, kubelet записав `HTTP probe failed with statuscode: 502`.

### Чому пауза не всередині агента

Агент відкриває issue в ту саму секунду, коли watch приносить першу Warning. Далі kubelet сам розтягує стани pull.

```mermaid
sequenceDiagram
  participant Kubelet
  participant Agent as alwayson :18114
  participant XRay as X-Ray :18087
  participant Decision as gemini-decision-1
  participant Reflect as reflection

  Note over Kubelet: 13:39:03
  Kubelet->>Agent: Failed, shop-backend-0
  Kubelet->>Agent: ErrImagePull, той самий reason
  Agent->>XRay: remember обидва факти
  Agent->>Agent: iss-3 відкрито, потім occurrence 2
  Agent->>Decision: один виклик для generation 1
  Decision-->>Agent: 364 мс, generation уже 2, stale

  Note over Kubelet: 13:39:06
  Kubelet->>Agent: Unhealthy 502, shop-frontend-0
  Agent->>Agent: допис до iss-1, рішення не ставиться в чергу

  Note over Kubelet: 13:39:29, пауза 26 с
  Kubelet->>Agent: ImagePullBackOff
  Agent->>Agent: допис до iss-3, occurrence 3

  Note over Reflect: 13:39:48
  Agent->>Reflect: issue_change, iss-3, обхід debounce

  Note over Kubelet: 13:39:54
  Kubelet->>Agent: Unhealthy, shop-backend-0, одна подія
  Agent->>XRay: remember
  Agent->>Decision: iss-4, generation 1
  Decision-->>Agent: 177 мс, verdict critical, applied

  Note over Reflect: 13:40:01 і 13:40:56
  Reflect-->>Agent: обидва проходи stale, memory_written 0
```

Той самий розрив на шкалі:

```mermaid
flowchart LR
  A["13:39:03<br/>Failed + ErrImagePull<br/>iss-3 stale"]
  B["13:39:06<br/>frontend 502<br/>допис до iss-1"]
  C["13:39:29<br/>ImagePullBackOff<br/>допис до iss-3"]
  D["13:39:54<br/>backend Unhealthy<br/>iss-4 applied critical"]
  A --> B --> C --> D
```

`Failed` і `ErrImagePull` мають різні тексти, тому dedup їх не ховає. Обидва reason однакові (`Failed`), тож це один ключ інциденту: сервіс, reason, involved Pod. Перша подія створює issue і ставить у чергу один виклик `gemini-decision-1`. Друга, в ту саму секунду, збільшує generation. Відповідь моделі для generation 1 відкидається, навіть якщо HTTP уже завершився. Саме це сталось з `iss-3`: модель відповіла за 364 мс, а severity лишилась стартова `warning`.

`ImagePullBackOff` прийшов через 26 секунд. Це вже інший текст, але той самий reason, тож знову лише допис. Нового виклику рішення немає.

`Unhealthy` це інший reason, тому новий issue. Подія одна, generation не зрушила, clamp дозволив один крок `warning` → `critical`. `clamp` у логу `false`, бо вердикт і збережена severity збігаються.

### Reflection під час рухомого знімка

Обидва проходи йшли на `gemini-3-flash-preview`, промпт `p07-1`, тригер `issue_change`. Warning обходить паузу між проходами, тому створення `iss-3` не чекало хвилину.

| Прохід | Вікно | Запити | Токени in / out | Підсумок |
|---|---|---|---|---|
| 1, через `iss-3` | 13:39:48–13:40:01 | 5, 12 викликів інструментів | 17404 / 2398 | `stale`, записів у пам’ять 0 |
| 2, через `iss-4` | 13:40:46–13:40:56 | 4, 8 викликів інструментів | 13840 / 1874 | `stale`, записів у пам’ять 0 |

Перший прохід уже йшов, коли о 13:39:55 відкрився `iss-4`. Перед записом нотаток reflection ще раз знімає відкриті issue. Відбиток не збігся зі знімком на старті, тож `remember` для цього проходу пропущено. Другий прохід теж завершився `stale` і `memory_written` 0. У його траєкторії submit валідний, а запропоновані записи позначені `write omitted`. Нової Warning між 13:40:46 і 13:40:56 у логу немає.

Текст другого підсумку: чотири відкриті issue, два critical `Unhealthy` і два warning `Failed`, і що `shop-frontend-0` залежить від `shop-backend-0`.

### Що це показує порівняно з лекцією

У лектора `first_seen` і час applied-вердикта були однією секундою, а наступні pull-події дописувались пізніше. Тут та сама механіка, з однією різницею в першій парі подій. `Failed` і `ErrImagePull` прийшли в одну секунду, тому вердикт pull-issue не сів. Окрема readiness-подія через 51 секунду сіла, бо була одна. Пауза, яку видно в UI між рядками, це розклад kubelet. Обробити вже доставлену Warning агент встигає швидше ніж за секунду.
