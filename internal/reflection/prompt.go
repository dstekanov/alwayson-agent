package reflection

// contract is appended after the prompt loaded from X-Ray. It is not stored.
// Tool declarations stay in toolDecls.
const contract = `

---
Output contract (enforced by the agent): finish by calling submit_reflection exactly once. health_summary (one or two sentences) is required. At most 3 memory add/replace items per pass; expire or reject only items listed in the current memory. Messages are optional and usually empty. A prediction alone never confirms an issue.`
