# Як знову отримати issue, і де тут System 1 та System 2

Агент уже працює: `./bin/alwayson` на `http://127.0.0.1:18114`, namespace `shop`, контекст `kind-alwayson-learn`. Це звичайний процес на Mac, не под. Після останнього рестарту в namespace `shop` не лишилось об'єктів `events.k8s.io`, тому `/api/issues` порожній. Старі `iss-*` жили лише в пам'яті попереднього процесу.

Не перезапускайте агента, якщо хочете побачити нові рядки в цьому ж UI. Рестарт стирає issue і починає нумерацію знову.

Контекст kubectl лишається `docker-desktop`. У кожній команді нижче контекст заданий прапорцем.

## Команди, після яких з'являться issue

У одному вікні дивіться лог. У другому зламайте образ.

```bash
tail -f /tmp/alwayson-learn-demo/alwayson-18114.log
```

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-frontend \
  shop-frontend=example.invalid/shop-frontend:missing
```

Перша Warning відкриває issue в ту ж секунду, коли watch її доставляє. Kubelet пише `Failed` і `ErrImagePull` майже разом, потім через десятки секунд `ImagePullBackOff`, ще пізніше `Unhealthy`. Сторінка: `http://127.0.0.1:18114/#issues`.

Повернути под. Issue після Ready самі не закриваються.

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-frontend shop-frontend=nginx:1.27-alpine
kubectl --context kind-alwayson-learn -n shop delete pod shop-frontend-0
kubectl --context kind-alwayson-learn -n shop rollout status \
  statefulset/shop-frontend --timeout=180s
```

Один чистий виклик System 1, без пачки pull-подій. `shop-backend-0` має blast `0.45`, тож старт буде `warning`. Не додавайте другу подію з тим самим reason, поки в логу не з'явиться `decision`.

```bash
kubectl --context kind-alwayson-learn -n shop apply -f - <<'EOF'
apiVersion: events.k8s.io/v1
kind: Event
metadata:
  name: shop-decision-once
  namespace: shop
eventTime: "2026-12-08T02:00:00.000000Z"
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
  lastObservedTime: "2026-12-08T02:00:00.000000Z"
EOF
```

Прибрати симуляцію. Видалення події issue не закриває.

```bash
kubectl --context kind-alwayson-learn -n shop delete event.events.k8s.io shop-decision-once
```

## Де на слайді наш код

```mermaid
flowchart TB
  SRC["Event sources<br/>kubelet пише Warning в API kind"]
  SRC --> S1

  subgraph S1box ["System 1, швидкий цикл, internal/controller + internal/analyzer"]
    S1["Normalization: Event стає Summary"]
    S1 --> DEDUP["Dedup: перша подія одразу, повтор того самого тексту ховається 5 хв"]
    DEDUP --> CLS{"Classification за blast<br/>0.2 warning, 0.5 critical"}
    CLS -->|"Normal, або не Warning"| NOISE["Noise: Drop"]
    CLS -->|"blast нижче 0.2, або сервіс не в каталозі"| SIG["Signal: Remember у X-Ray, issue немає"]
    CLS -->|"warning або critical"| ISS["Issue + Decision1<br/>gemini-decision-1, один виклик, без інструментів"]
  end

  ISS --> S2
  subgraph S2box ["System 2, повільний цикл, internal/reflection"]
    S2["Reflection: gemini-3.8-flash"]
    S2 --> EVD["Evidence: get_issues, get_events, get_services, search_memory"]
    EVD --> KNOW["submit_reflection: summary і до 3 нотаток"]
  end

  SIG --> XR["X-Ray :18087<br/>catalog + session"]
  ISS --> XR
  KNOW --> XR
  XR --> UI["UI :18114, MCP, чат"]
```

System 1 не чекає System 2. Рядок issue і вердикт `gemini-decision-1` з'являються за сотні мілісекунд. System 2 це інший виклик моделі, пізніше, з інструментами. На цьому процесі перша перевірка через `--reflection-start-delay=1m`, зміна warning-issue ще йде через debounce 45 с. System 2 severity не змінює і `gemini-decision-1` не викликає.

| Що бачите | System 1 | System 2 |
|---|---|---|
| Лог | `issue opened`, `component=decision`, `method=decisions`, модель `gemini-decision-1` | `reflection pass starting`, `method=generateContent`, модель `gemini-3.8-flash`, `reflection pass done` |
| UI | картка issue, блок Last decision | банер health і вкладка Usage |
| Час | та сама секунда, що й перша Warning | хвилина і довше, кілька ходів з інструментами |

`Failed` і `ErrImagePull` мають один reason, тож це один issue. Друга подія в ту саму секунду зрушує generation, і вердикт System 1 стає `stale`. `Unhealthy` це інший reason і інший issue. Саме на ньому Decision1 зазвичай встигає сісти.

## Learning loop

На слайді стрілка з System 2 назад у System 1 означає: набуті знання можуть вплинути на наступне рішення. У цьому коді петля така.

```mermaid
flowchart LR
  D1["System 1<br/>Decision1"]
  MEM["X-Ray session<br/>факти подій і нотатки reflection"]
  R["System 2<br/>reflection"]
  D1 -->|"remember факту, не текст вердикта"| MEM
  R -->|"до 3 нотаток, якщо знімок issue не зрушив"| MEM
  MEM -->|"search_memory і recall_memory"| R
  D1 -->|"наступний виклик бачить лише typed history<br/>інших issue цього процесу"| D1
```

Текст нотаток reflection у `gemini-decision-1` не відправляється. Туди не входять blast, стартова severity і тіло пам'яті. Наступний System 1 бачить ідентичність інших відкритих issue: reason, об'єкт, час. Наступний System 2 може прочитати нотатки через `search_memory`. Це і є learning loop тут: пам'ять живить наступний повільний прохід, а не підміняє швидкий вердикт.

Зараз System 2 на цих процесах до моделі не доходить. Пошук промпта в X-Ray повертає відповідь більшу за 65536 байт, лог пише `prompt_status=outage`, прохід завершується `failed` з нулем `generateContent`. Issue від цього не залежать: System 1 відкриває їх і без успішної рефлексії.
