# Навчальна сесія: демо shop

Як спрацював локальний прогін на `kind-alwayson-learn`, namespace `shop`. UI агента: `http://127.0.0.1:18114/`. Демо X-Ray: `http://127.0.0.1:18087/`.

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
