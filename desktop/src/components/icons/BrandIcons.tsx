import { useId } from 'react';

export function ModexMark({ size = 24 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 28 28" fill="none" aria-hidden="true">
      <rect width="28" height="28" rx="8" fill="var(--mx-surface)" />
      <g
        transform="translate(2 2)"
        stroke="var(--mx-accent)"
        strokeWidth="2.55"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <path d="M4.3 5.2L7.5 8.4L4.3 11.6" />
        <path d="M4.3 15.6V18.7" />
        <path d="M8.9 18.7H15.1" />
        <path d="M11.1 11.9L12.8 13.6L19.7 5.2V18.7" />
      </g>
    </svg>
  );
}

export function AgentIcon({ agent, size = 18 }: { agent: string; size?: number }) {
  const uid = useId().replace(/:/g, '');
  const id = agent.trim().toLowerCase();

  if (id === 'claude' || id === 'claude-code') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <path
          fill="var(--mx-claude-brand, #D97757)"
          fillRule="evenodd"
          d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 0 1-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z"
        />
      </svg>
    );
  }

  if (id === 'opencode') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <path fill="currentColor" fillRule="evenodd" d="M4,2 H20 V22 H4 Z M8,6 V18 H16 V6 Z" />
        <path fill="currentColor" fillOpacity="0.42" d="M8,10 H16 V18 H8 Z" />
      </svg>
    );
  }

  if (id === 'antigravity') {
    const clipId = `agy-clip-${uid}`;
    const g1 = `agy-g1-${uid}`;
    const g2 = `agy-g2-${uid}`;
    const g3 = `agy-g3-${uid}`;
    const g4 = `agy-g4-${uid}`;
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <defs>
          <clipPath id={clipId}>
            <path d="M21.751,22.607c1.34,1.005 3.35,0.335 1.508,-1.508C17.73,15.74 18.904,1 12.037,1 5.17,1 6.342,15.74 0.815,21.1c-2.01,2.009 0.167,2.511 1.507,1.506 5.192,-3.517 4.857,-9.714 9.715,-9.714 4.857,0 4.522,6.197 9.714,9.715z" />
          </clipPath>
          <radialGradient id={g1} cx="5.2" cy="8.8" r="10.5" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#00B95C" />
            <stop offset="0.38" stopColor="#00B95C" stopOpacity="0.8" />
            <stop offset="0.75" stopColor="#00B95C" stopOpacity="0.2" />
            <stop offset="1" stopColor="#00B95C" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={g2} cx="10.2" cy="2.2" r="7.8" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#FFE432" />
            <stop offset="0.42" stopColor="#FBBC04" stopOpacity="0.9" />
            <stop offset="0.78" stopColor="#FBBC04" stopOpacity="0.25" />
            <stop offset="1" stopColor="#FBBC04" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={g3} cx="17.0" cy="5.2" r="9.8" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#FC413D" />
            <stop offset="0.4" stopColor="#FC413D" stopOpacity="0.88" />
            <stop offset="0.75" stopColor="#FC413D" stopOpacity="0.25" />
            <stop offset="1" stopColor="#FC413D" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={g4} cx="12.0" cy="14.5" r="9.5" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#3186FF" stopOpacity="0.92" />
            <stop offset="0.45" stopColor="#3186FF" stopOpacity="0.7" />
            <stop offset="0.8" stopColor="#3186FF" stopOpacity="0.15" />
            <stop offset="1" stopColor="#3186FF" stopOpacity="0" />
          </radialGradient>
        </defs>
        <g transform="translate(1.2 1.15) scale(0.9)" clipPath={`url(#${clipId})`}>
          <rect x="-2" y="-2" width="28" height="28" fill="#3186FF" />
          <rect x="-2" y="-2" width="28" height="28" fill={`url(#${g1})`} />
          <rect x="-2" y="-2" width="28" height="28" fill={`url(#${g2})`} />
          <rect x="-2" y="-2" width="28" height="28" fill={`url(#${g3})`} />
          <rect x="-2" y="-2" width="28" height="28" fill={`url(#${g4})`} />
        </g>
      </svg>
    );
  }

  // Codex / OpenAI default
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
      <path
        fill="currentColor"
        d="M22.2819 9.8211a5.9847 5.9847 0 0 0-.5157-4.9108 6.0462 6.0462 0 0 0-6.5098-2.9A6.0651 6.0651 0 0 0 4.9807 4.1818a5.9847 5.9847 0 0 0-3.9977 2.9 6.0462 6.0462 0 0 0 .7427 7.0966 5.98 5.98 0 0 0 .511 4.9107 6.051 6.051 0 0 0 6.5146 2.9001A5.9847 5.9847 0 0 0 13.2599 24a6.0557 6.0557 0 0 0 5.7718-4.2058 5.9894 5.9894 0 0 0 3.9977-2.9001 6.0557 6.0557 0 0 0-.7475-7.0729zm-9.022 12.6081a4.4755 4.4755 0 0 1-2.8764-1.0408l.1419-.0804 4.7783-2.7582a.7948.7948 0 0 0 .3927-.6813v-6.7369l2.02 1.1686a.071.071 0 0 1 .038.052v5.5826a4.504 4.504 0 0 1-4.4945 4.4944zm-9.6607-4.1254a4.4708 4.4708 0 0 1-.5346-3.0137l.142.0852 4.783 2.7582a.7712.7712 0 0 0 .7806 0l5.8428-3.3685v2.3324a.0804.0804 0 0 1-.0332.0615L9.74 19.9502a4.4992 4.4992 0 0 1-6.1408-1.6464zM2.3408 7.8956a4.485 4.485 0 0 1 2.3655-1.9728V11.6a.7664.7664 0 0 0 .3879.6765l5.8144 3.3543-2.0201 1.1685a.0757.0757 0 0 1-.071 0l-4.8303-2.7865A4.504 4.504 0 0 1 2.3408 7.872zm16.5963 3.8558L13.1038 8.364 15.1192 7.2a.0757.0757 0 0 1 .071 0l4.8303 2.7913a4.4944 4.4944 0 0 1-.6765 8.1042v-5.6772a.79.79 0 0 0-.407-.667zm2.0107-3.0231l-.142-.0852-4.7735-2.7818a.7759.7759 0 0 0-.7854 0L9.409 9.2297V6.8974a.0662.0662 0 0 1 .0284-.0615l4.8303-2.7866a4.4992 4.4992 0 0 1 6.6802 4.66zM8.3065 12.863l-2.02-1.1638a.0804.0804 0 0 1-.038-.0567V6.0742a4.4992 4.4992 0 0 1 7.3757-3.4537l-.142.0805L8.704 5.459a.7948.7948 0 0 0-.3927.6813zm1.0976-2.3654l2.602-1.4998 2.6069 1.4998v2.9994l-2.5974 1.4997-2.6067-1.4997Z"
      />
    </svg>
  );
}

export type ModelBrandId =
  | 'orchestrator'
  | 'claude'
  | 'gemini'
  | 'deepseek'
  | 'qwen'
  | 'kimi'
  | 'glm'
  | 'llama'
  | 'mistral'
  | 'openai'
  | 'unknown';

export function isOrchestratorModel(modelId: string, displayName = ''): boolean {
  return modelId.toLowerCase().includes('orchestrator') || displayName.toLowerCase().includes('orchestrator');
}

function familyPattern(pattern: string): RegExp {
  return new RegExp(`(?:^|[^a-z0-9])(?:${pattern})[0-9]*(?:$|[^a-z0-9])`, 'i');
}

const MODEL_BRAND_RULES: Array<[Exclude<ModelBrandId, 'orchestrator' | 'unknown'>, RegExp]> = [
  ['claude', familyPattern('claude|opus|sonnet|haiku|fable')],
  ['gemini', familyPattern('gemini')],
  ['deepseek', familyPattern('deepseek')],
  ['qwen', familyPattern('qwen|qwq')],
  ['kimi', familyPattern('kimi|moonshot')],
  ['glm', familyPattern('glm|chatglm')],
  ['llama', familyPattern('llama')],
  ['mistral', familyPattern('mistral|mixtral|ministral|devstral|codestral|pixtral|magistral')],
  ['openai', familyPattern('openai|gpt(?:[0-9]+o)?|codex|o[1-9]')],
];

export function resolveModelBrand(id: string, label = ''): ModelBrandId {
  if (isOrchestratorModel(id, label)) return 'orchestrator';
  const tailId = (id.split('/').pop() || id).trim();
  for (const [brand, rx] of MODEL_BRAND_RULES) {
    if (rx.test(tailId)) return brand;
  }
  const cleanLabel = label.trim();
  if (cleanLabel && cleanLabel.toLowerCase() !== id.trim().toLowerCase()) {
    for (const [brand, rx] of MODEL_BRAND_RULES) {
      if (rx.test(cleanLabel)) return brand;
    }
  }
  return 'unknown';
}

export function ModelIcon({
  modelId,
  label = '',
  size = 16,
}: {
  modelId: string;
  label?: string;
  size?: number;
}) {
  const uid = useId().replace(/:/g, '');
  const brand = resolveModelBrand(modelId, label);

  if (brand === 'orchestrator') {
    return <AgentIcon agent="antigravity" size={size} />;
  }
  if (brand === 'claude') {
    return <AgentIcon agent="claude" size={size} />;
  }
  if (brand === 'openai') {
    return <AgentIcon agent="codex" size={size} />;
  }
  if (brand === 'gemini') {
    const clipId = `gem-clip-${uid}`;
    const gRed = `gem-r-${uid}`;
    const gYellow = `gem-y-${uid}`;
    const gGreen = `gem-g-${uid}`;
    const gBlue = `gem-b-${uid}`;
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <defs>
          <clipPath id={clipId}>
            <path d="M20.616 10.835a14.147 14.147 0 0 1 -4.45 -3.001 14.111 14.111 0 0 1 -3.678 -6.452 .503 .503 0 0 0 -.975 0 14.134 14.134 0 0 1 -3.679 6.452 14.155 14.155 0 0 1 -4.45 3.001 c-.65.28-1.318.505-2.002.678a.502 .502 0 0 0 0 .975 c.684.172 1.35.397 2.002.677a14.147 14.147 0 0 1 4.45 3.001 14.112 14.112 0 0 1 3.679 6.453 .502 .502 0 0 0 .975 0 c.172-.685.397-1.351.677-2.003a14.145 14.145 0 0 1 3.001 -4.45 14.113 14.113 0 0 1 6.453 -3.678 .503 .503 0 0 0 0 -.975 13.245 13.245 0 0 1 -2.003 -.678 z" />
          </clipPath>
          <radialGradient id={gRed} cx="12.0" cy="2.8" r="10.5" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#FC413D" />
            <stop offset="0.4" stopColor="#FC413D" stopOpacity="0.88" />
            <stop offset="0.78" stopColor="#FC413D" stopOpacity="0.2" />
            <stop offset="1" stopColor="#FC413D" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={gYellow} cx="3.2" cy="12.0" r="10.5" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#FFD426" />
            <stop offset="0.42" stopColor="#FBBC04" stopOpacity="0.9" />
            <stop offset="0.78" stopColor="#FBBC04" stopOpacity="0.2" />
            <stop offset="1" stopColor="#FBBC04" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={gGreen} cx="12.0" cy="21.2" r="10.5" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#00B95C" />
            <stop offset="0.42" stopColor="#00B95C" stopOpacity="0.85" />
            <stop offset="0.78" stopColor="#00B95C" stopOpacity="0.2" />
            <stop offset="1" stopColor="#00B95C" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={gBlue} cx="20.4" cy="12.0" r="11.0" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#3186FF" />
            <stop offset="0.48" stopColor="#3186FF" stopOpacity="0.8" />
            <stop offset="1" stopColor="#3186FF" stopOpacity="0" />
          </radialGradient>
        </defs>
        <g clipPath={`url(#${clipId})`}>
          <rect x="0" y="0" width="24" height="24" fill="#3186FF" />
          <rect x="0" y="0" width="24" height="24" fill={`url(#${gRed})`} />
          <rect x="0" y="0" width="24" height="24" fill={`url(#${gYellow})`} />
          <rect x="0" y="0" width="24" height="24" fill={`url(#${gGreen})`} />
          <rect x="0" y="0" width="24" height="24" fill={`url(#${gBlue})`} />
        </g>
      </svg>
    );
  }
  if (brand === 'deepseek') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <path
          fill="#4D6BFE"
          fillRule="evenodd"
          clipRule="evenodd"
          d="M23.748 4.482c-.254-.124-.364.113-.512.234-.051.039-.094.09-.137.136-.372.397-.806.657-1.373.626-.829-.046-1.537.214-2.163.848-.133-.782-.575-1.248-1.247-1.548-.352-.156-.708-.311-.955-.65-.172-.241-.219-.51-.305-.774-.055-.16-.11-.323-.293-.35-.2-.031-.278.136-.356.276-.313.572-.434 1.202-.422 1.84.027 1.436.633 2.58 1.838 3.393.137.093.172.187.129.323-.082.28-.18.552-.266.833-.055.179-.137.217-.329.14a5.526 5.526 0 0 1 -1.736 -1.18 c-.857-.828-1.631-1.742-2.597-2.458a11.365 11.365 0 0 0 -.689 -.471 c-.985-.957.13-1.743.388-1.836.27-.098.093-.432-.779-.428-.872.004-1.67.295-2.687.684a3.055 3.055 0 0 1 -.465 .137 9.597 9.597 0 0 0 -2.883 -.102 c-1.885.21-3.39 1.102-4.497 2.623C.082 8.606-.231 10.684.152 12.85c.403 2.284 1.569 4.175 3.36 5.653 1.858 1.533 3.997 2.284 6.438 2.14 1.482-.085 3.133-.284 4.994-1.86.47.234.962.327 1.78.397.63.059 1.236-.03 1.705-.128.735-.156.684-.837.419-.961-2.155-1.004-1.682-.595-2.113-.926 1.096-1.296 2.746-2.642 3.392-7.003.05-.347.007-.565 0-.845-.004-.17.035-.237.23-.256a4.173 4.173 0 0 0 1.545 -.475 c1.396-.763 1.96-2.015 2.093-3.517.02-.23-.004-.467-.247-.588zM11.581 18c-2.089-1.642-3.102-2.183-3.52-2.16-.392.024-.321.471-.235.763.09.288.207.486.371.739.114.167.192.416-.113.603-.673.416-1.842-.14-1.897-.167-1.361-.802-2.5-1.86-3.301-3.307-.774-1.393-1.224-2.887-1.298-4.482-.02-.386.093-.522.477-.592a4.696 4.696 0 0 1 1.529 -.039 c2.132.312 3.946 1.265 5.468 2.774.868.86 1.525 1.887 2.202 2.891.72 1.066 1.494 2.082 2.48 2.914.348.292.625.514.891.677-.802.09-2.14.11-3.054-.614zm1-6.44a.306 .306 0 0 1 .415 -.287 .302 .302 0 0 1 .2 .288 .306 .306 0 0 1 -.31 .307 .303 .303 0 0 1 -.304 -.308 zm3.11 1.596c-.2.081-.399.151-.59.16a1.245 1.245 0 0 1 -.798 -.254 c-.274-.23-.47-.358-.552-.758a1.73 1.73 0 0 1 .016 -.588 c.07-.327-.008-.537-.239-.727-.187-.156-.426-.199-.688-.199a.559 .559 0 0 1 -.254 -.078 c-.11-.054-.2-.19-.114-.358.028-.054.16-.186.192-.21.356-.202.767-.136 1.146.016.352.144.618.408 1.001.782.391.451.462.576.685.914.176.265.336.537.445.848.067.195-.019.354-.25.452z"
        />
      </svg>
    );
  }
  if (brand === 'qwen') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <path
          fill="#6B63FF"
          fillRule="evenodd"
          clipRule="evenodd"
          d="M19.713 2.825h-5.907c0-.251-.066-.503-.196-.728L12.819.728A1.46 1.46 0 0 0 11.559 0 h-1.58c-.52 0-1 .275-1.26.728l-2.42 4.19a1.45 1.45 0 0 0 0 1.453 l.791 1.37c.26.448.74.727 1.26.727h11.36c.52 0 1-.275 1.26-.728l.79-1.37a1.45 1.45 0 0 0 0 -1.451 l-.79-1.37a1.46 1.46 0 0 0 -1.26 -.728 zM.195 9.905l2.951 5.115a1.46 1.46 0 0 0 -.531 .531 l-.791 1.37a1.45 1.45 0 0 0 0 1.452 l.79 1.37c.26.448.74.727 1.26.727h4.84c.52 0 1-.275 1.26-.728l.79-1.37a1.45 1.45 0 0 0 0 -1.451 L5.086 7.083a1.46 1.46 0 0 0 -1.26 -.728 h-1.58c-.52 0-1 .276-1.26.728l-.79 1.37a1.45 1.45 0 0 0 0 1.452 m15.888 13.367 2.951-5.115c.217.125.469.196.728.196h1.582c.52 0 1-.275 1.26-.728l.79-1.37a1.45 1.45 0 0 0 0 -1.451 l-2.42-4.191a1.46 1.46 0 0 0 -1.259 -.728 h-1.582c-.52 0-1 .276-1.259.728l-5.678 9.838a1.45 1.45 0 0 0 0 1.452 l.79 1.37c.26.448.74.727 1.26.727h1.582c.52 0 1-.275 1.26-.728z"
        />
      </svg>
    );
  }
  if (brand === 'kimi') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <path
          fill="#3271FF"
          fillRule="evenodd"
          clipRule="evenodd"
          d="M21.846 0a1.923 1.923 0 1 1 0 3.846 H20.15a.226 .226 0 0 1 -.227 -.226 V1.923C19.923.861 20.784 0 21.846 0z"
        />
        <path
          fill="currentColor"
          fillRule="evenodd"
          clipRule="evenodd"
          d="M11.065 11.199l7.257-7.2c.137-.136.06-.41-.116-.41H14.3a.164 .164 0 0 0 -.117 .051 l-7.82 7.756c-.122.12-.302.013-.302-.179V3.82c0-.127-.083-.23-.185-.23H3.186c-.103 0-.186.103-.186.23V19.77c0 .128.083.23.186.23h2.69c.103 0 .186-.102.186-.23v-3.25c0-.069.025-.135.069-.178l2.424-2.406a.158 .158 0 0 1 .205 -.023 l6.484 4.772a7.677 7.677 0 0 0 3.453 1.283 c.108.012.2-.095.2-.23v-3.06c0-.117-.07-.212-.164-.227a5.028 5.028 0 0 1 -2.027 -.807 l-5.613-4.064c-.117-.078-.132-.279-.028-.381z"
        />
      </svg>
    );
  }
  if (brand === 'glm') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <path
          fill="#4E73FF"
          fillRule="evenodd"
          clipRule="evenodd"
          d="M11.991 23.503a.24 .24 0 0 0 -.244 .248 .24 .24 0 0 0 .244 .249 .24 .24 0 0 0 .245 -.249 .24 .24 0 0 0 -.22 -.247 l-.025-.001zM9.671 5.365a1.697 1.697 0 0 1 1.099 2.132 l-.071.172-.016.04-.018.054c-.07.16-.104.32-.104.498-.035.71.47 1.279 1.186 1.314h.366c1.309.053 2.338 1.173 2.286 2.523-.052 1.332-1.152 2.38-2.478 2.327h-.174c-.715.018-1.274.64-1.239 1.368 0 .124.018.23.053.337.209.373.54.658.96.8.75.23 1.517-.125 1.9-.782l.018-.035c.402-.64 1.17-.96 1.92-.711.854.284 1.378 1.226 1.099 2.167a1.661 1.661 0 0 1 -2.077 1.102 1.711 1.711 0 0 1 -.907 -.711 l-.017-.035c-.2-.323-.463-.58-.851-.711l-.056-.018a1.646 1.646 0 0 0 -1.954 .746 1.66 1.66 0 0 1 -1.065 .764 1.677 1.677 0 0 1 -1.989 -1.279 c-.209-.906.332-1.83 1.257-2.043a1.51 1.51 0 0 1 .296 -.035 h.018c.68-.071 1.151-.622 1.116-1.333a1.307 1.307 0 0 0 -.227 -.693 2.515 2.515 0 0 1 -.366 -1.403 2.39 2.39 0 0 1 .366 -1.208 c.14-.195.21-.444.227-.693.018-.71-.506-1.261-1.186-1.332l-.07-.018a1.43 1.43 0 0 1 -.299 -.07 l-.05-.019a1.7 1.7 0 0 1 -1.047 -2.114 1.68 1.68 0 0 1 2.094 -1.101 zm-5.575 10.11c.26-.264.639-.367.994-.27.355.096.633.379.728.74.095.362-.007.748-.267 1.013-.402.41-1.053.41-1.455 0a1.062 1.062 0 0 1 0 -1.482 zm14.845-.294c.359-.09.738.024.992.297.254.274.344.665.237 1.025-.107.36-.396.634-.756.718-.551.128-1.1-.22-1.23-.781a1.05 1.05 0 0 1 .757 -1.26 zm-.064-4.39c.314.32.49.753.49 1.206 0 .452-.176.886-.49 1.206-.315.32-.74.5-1.185.5-.444 0-.87-.18-1.184-.5a1.727 1.727 0 0 1 0 -2.412 1.654 1.654 0 0 1 2.369 0 zm-11.243.163c.364.484.447 1.128.218 1.691a1.665 1.665 0 0 1 -2.188 .923 c-.855-.36-1.26-1.358-.907-2.228a1.68 1.68 0 0 1 1.33 -1.038 c.593-.08 1.183.169 1.547.652zm11.545-4.221c.368 0 .708.2.892.524.184.324.184.724 0 1.048a1.026 1.026 0 0 1 -.892 .524 c-.568 0-1.03-.47-1.03-1.048 0-.579.462-1.048 1.03-1.048zm-14.358 0c.368 0 .707.2.891.524.184.324.184.724 0 1.048a1.026 1.026 0 0 1 -.891 .524 c-.569 0-1.03-.47-1.03-1.048 0-.579.461-1.048 1.03-1.048zm10.031-1.475c.925 0 1.675.764 1.675 1.706s-.75 1.705-1.675 1.705-1.674-.763-1.674-1.705c0-.942.75-1.706 1.674-1.706zm-2.626-.684c.362-.082.653-.356.761-.718a1.062 1.062 0 0 0 -.238 -1.028 1.017 1.017 0 0 0 -.996 -.294 c-.547.14-.881.7-.752 1.257.13.558.675.907 1.225.783zm0 16.876c.359-.087.644-.36.75-.72a1.062 1.062 0 0 0 -.237 -1.019 1.018 1.018 0 0 0 -.985 -.301 1.037 1.037 0 0 0 -.762 .717 c-.108.361-.017.754.239 1.028.245.263.606.377.953.305l.043-.01zM17.19 3.5a.631 .631 0 0 0 .628 -.64 c0-.355-.279-.64-.628-.64a.631 .631 0 0 0 -.628 .64 c0 .355.28.64.628.64zm-10.38 0a.631 .631 0 0 0 .628 -.64 c0-.355-.28-.64-.628-.64a.631 .631 0 0 0 -.628 .64 c0 .355.279.64.628.64zm-5.182 7.852a.631 .631 0 0 0 -.628 .64 c0 .354.28.639.628.639a.63 .63 0 0 0 .627 -.606 l.001-.034a.62 .62 0 0 0 -.628 -.64 zm5.182 9.13a.631 .631 0 0 0 -.628 .64 c0 .355.279.64.628.64a.631 .631 0 0 0 .628 -.64 c0-.355-.28-.64-.628-.64zm10.38.018a.631 .631 0 0 0 -.628 .64 c0 .355.28.64.628.64a.631 .631 0 0 0 .628 -.64 c0-.355-.279-.64-.628-.64zm5.182-9.148a.631 .631 0 0 0 -.628 .64 c0 .354.279.639.628.639a.631 .631 0 0 0 .628 -.64 c0-.355-.28-.64-.628-.64zm-.384-4.992a.24 .24 0 0 0 .244 -.249 .24 .24 0 0 0 -.244 -.249 .24 .24 0 0 0 -.244 .249 c0 .142.122.249.244.249zM11.991.497a.24 .24 0 0 0 .245 -.248 A.24 .24 0 0 0 11.99 0 a.24 .24 0 0 0 -.244 .249 c0 .133.108.236.223.247l.021.001zM2.011 6.36a.24 .24 0 0 0 .245 -.249 .24 .24 0 0 0 -.244 -.249 .24 .24 0 0 0 -.244 .249 .24 .24 0 0 0 .244 .249 zm0 11.263a.24 .24 0 0 0 -.243 .248 .24 .24 0 0 0 .244 .249 .24 .24 0 0 0 .244 -.249 .252 .252 0 0 0 -.244 -.248 zm19.995-.018a.24 .24 0 0 0 -.245 .248 .24 .24 0 0 0 .245 .25 .24 .24 0 0 0 .244 -.25 .252 .252 0 0 0 -.244 -.248 z"
        />
      </svg>
    );
  }
  if (brand === 'llama') {
    const gradId = `meta-g-${uid}`;
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <defs>
          <linearGradient id={gradId} x1="1" y1="18" x2="23" y2="6" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#0064E0" />
            <stop offset="0.55" stopColor="#0081FB" />
            <stop offset="1" stopColor="#38B6FF" />
          </linearGradient>
        </defs>
        <path
          fill={`url(#${gradId})`}
          fillRule="evenodd"
          clipRule="evenodd"
          d="M6.897 4c1.915 0 3.516.932 5.43 3.376l.282-.373c.19-.246.383-.484.58-.71l.313-.35C14.588 4.788 15.792 4 17.225 4c1.273 0 2.469.557 3.491 1.516l.218.213c1.73 1.765 2.917 4.71 3.053 8.026l.011.392.002.25c0 1.501-.28 2.759-.818 3.7l-.14.23-.108.153c-.301.42-.664.758-1.086 1.009l-.265.142-.087.04a3.493 3.493 0 0 1 -.302 .118 4.117 4.117 0 0 1 -1.33 .208 c-.524 0-.996-.067-1.438-.215-.614-.204-1.163-.56-1.726-1.116l-.227-.235c-.753-.812-1.534-1.976-2.493-3.586l-1.43-2.41-.544-.895-1.766 3.13-.343.592C7.597 19.156 6.227 20 4.356 20c-1.21 0-2.205-.42-2.936-1.182l-.168-.184c-.484-.573-.837-1.311-1.043-2.189l-.067-.32a8.69 8.69 0 0 1 -.136 -1.288 L0 14.468c.002-.745.06-1.49.174-2.23l.1-.573c.298-1.53.828-2.958 1.536-4.157l.209-.34c1.177-1.83 2.789-3.053 4.615-3.16L6.897 4zm-.033 2.615l-.201.01c-.83.083-1.606.673-2.252 1.577l-.138.199-.01.018c-.67 1.017-1.185 2.378-1.456 3.845l-.004.022a12.591 12.591 0 0 0 -.207 2.254 l.002.188c.004.18.017.36.04.54l.043.291c.092.503.257.908.486 1.208l.117.137c.303.323.698.492 1.17.492 1.1 0 1.796-.676 3.696-3.641l2.175-3.4.454-.701-.139-.198C9.11 7.3 8.084 6.616 6.864 6.616zm10.196-.552l-.176.007c-.635.048-1.223.359-1.82.933l-.196.198c-.439.462-.887 1.064-1.367 1.807l.266.398c.18.274.362.56.55.858l.293.475 1.396 2.335.695 1.114c.583.926 1.03 1.6 1.408 2.082l.213.262c.282.326.529.54.777.673l.102.05c.227.1.457.138.718.138.176.002.35-.023.518-.073.338-.104.61-.32.813-.637l.095-.163.077-.162c.194-.459.29-1.06.29-1.785l-.006-.449c-.08-2.871-.938-5.372-2.2-6.798l-.176-.189c-.67-.683-1.444-1.074-2.27-1.074z"
        />
      </svg>
    );
  }
  if (brand === 'mistral') {
    const gradId = `mis-g-${uid}`;
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
        <defs>
          <linearGradient id={gradId} x1="12" y1="3.4" x2="12" y2="20.543" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#FFD800" />
            <stop offset="0.25" stopColor="#FFAF00" />
            <stop offset="0.5" stopColor="#FF8205" />
            <stop offset="0.75" stopColor="#FA500F" />
            <stop offset="1" stopColor="#E10500" />
          </linearGradient>
        </defs>
        <path
          fill={`url(#${gradId})`}
          fillRule="evenodd"
          clipRule="evenodd"
          d="M3.428 3.4h3.429v3.428h3.429v3.429h-.002 3.431V6.828h3.427V3.4h3.43v13.714H24v3.429H13.714v-3.428h-3.428v-3.429h-3.43v3.428h3.43v3.429H0v-3.429h3.428V3.4zm10.286 13.715h3.428v-3.429h-3.427v3.429z"
        />
      </svg>
    );
  }

  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0, opacity: 0.72 }}>
      <path
        d="M12 2.5L14.2 9.8L21.5 12L14.2 14.2L12 21.5L9.8 14.2L2.5 12L9.8 9.8L12 2.5Z"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function BrowserBrandIcon({
  brand = 'internal',
  size = 14,
}: {
  brand?: string;
  size?: number;
}) {
  const uid = useId().replace(/:/g, '');
  const norm = (brand || 'internal').trim().toLowerCase();

  if (norm === 'chrome' || norm === 'google-chrome') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="chrome" style={{ flexShrink: 0 }}>
        <path fill="#EA4335" d="M12 2a10 10 0 0 1 8.66 5H12a5 5 0 0 0-4.33 2.5L4.04 5.95A9.98 9.98 0 0 1 12 2z" />
        <path fill="#FBBC05" d="M20.66 7A10 10 0 0 1 12 22l4.33-7.5A5 5 0 0 0 17 12c0-1.92-1.08-3.58-2.66-4.42L20.66 7z" />
        <path fill="#34A853" d="M12 22a10 10 0 0 1-7.96-16.05l3.63 6.3A5 5 0 0 0 12 17a4.96 4.96 0 0 0 4.33-2.5L12 22z" />
        <circle cx="12" cy="12" r="4.6" fill="#FFFFFF" />
        <circle cx="12" cy="12" r="3.6" fill="#4285F4" />
      </svg>
    );
  }

  if (norm === 'brave') {
    const gradId = `brave-g-${uid}`;
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="brave" style={{ flexShrink: 0 }}>
        <defs>
          <linearGradient id={gradId} x1="4" y1="2" x2="20" y2="22" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#FB542B" />
            <stop offset="1" stopColor="#FF2000" />
          </linearGradient>
        </defs>
        <path
          fill={`url(#${gradId})`}
          d="M12 1.8l3.1 1.6h3.2l1.4 3.2-1.1 2.9.6 2.7-1.6 5.1-3.2 3.1-2.4 1.8-2.4-1.8-3.2-3.1-1.6-5.1.6-2.7-1.1-2.9 1.4-3.2h3.2L12 1.8z"
        />
        <path
          fill="#FFFFFF"
          d="M12 5.4l3.6 1.5 1.1 2.3-2.1 1.1-1.4-.5-.4 2.4 1.9 2.2-1.3 2.5L12 18.1l-1.4-1.2-1.3-2.5 1.9-2.2-.4-2.4-1.4.5-2.1-1.1 1.1-2.3L12 5.4z"
        />
        <path fill="#FB542B" d="M12 12.6l1.7.8-.7 1.3h-2l-.7-1.3 1.7-.8z" />
      </svg>
    );
  }

  if (norm === 'chromium') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="chromium" style={{ flexShrink: 0 }}>
        <path fill="#1967D2" d="M12 2a10 10 0 0 1 8.66 5H12a5 5 0 0 0-4.33 2.5L4.04 5.95A9.98 9.98 0 0 1 12 2z" />
        <path fill="#AECBFA" d="M20.66 7A10 10 0 0 1 12 22l4.33-7.5A5 5 0 0 0 17 12c0-1.92-1.08-3.58-2.66-4.42L20.66 7z" />
        <path fill="#669DF6" d="M12 22a10 10 0 0 1-7.96-16.05l3.63 6.3A5 5 0 0 0 12 17a4.96 4.96 0 0 0 4.33-2.5L12 22z" />
        <circle cx="12" cy="12" r="4.6" fill="#FFFFFF" />
        <circle cx="12" cy="12" r="3.6" fill="#4285F4" />
      </svg>
    );
  }

  if (norm === 'edge' || norm === 'msedge') {
    const gradId = `edge-g-${uid}`;
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="edge" style={{ flexShrink: 0 }}>
        <defs>
          <linearGradient id={gradId} x1="3" y1="3" x2="21" y2="21" gradientUnits="userSpaceOnUse">
            <stop offset="0" stopColor="#0C59A4" />
            <stop offset="0.55" stopColor="#0078D4" />
            <stop offset="1" stopColor="#35C1F1" />
          </linearGradient>
        </defs>
        <path
          fill={`url(#${gradId})`}
          d="M12 2C6.48 2 2 6.48 2 12c0 4.2 2.6 7.8 6.28 9.28A7.3 7.3 0 0 1 7.2 17.5c0-3.3 2.3-5.9 5.5-5.9 1.9 0 3.3.9 3.8 2.1h5.35c.1-.56.15-1.12.15-1.7 0-5.52-4.48-10-10-10z"
        />
        <path
          fill="#2ECC71"
          fillOpacity="0.92"
          d="M12 22c3.56 0 6.68-1.86 8.45-4.66-1.9.72-4.4.96-6.95.22-2.7-.78-4.5-2.6-4.7-4.8-.18-2 .9-3.9 2.9-4.7-4.2.3-6.9 3.6-6.9 7.2 0 3.2 2.1 5.9 5.2 6.74.65.17 1.32.26 2 .26z"
        />
      </svg>
    );
  }

  if (norm === 'vivaldi') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="vivaldi" style={{ flexShrink: 0 }}>
        <circle cx="12" cy="12" r="10" fill="#EF3939" />
        <path fill="#FFFFFF" d="M7.2 8.2a1.2 1.2 0 0 1 2.2-.65l3.05 5.3a1.45 1.45 0 0 0 2.55-.05l1.6-3a1.15 1.15 0 0 1 2.02 1.1l-4.5 7.9a2.1 2.1 0 0 1-3.64 0L7.2 8.2z" />
      </svg>
    );
  }

  if (norm === 'opera') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="opera" style={{ flexShrink: 0 }}>
        <circle cx="12" cy="12" r="10" fill="#FF1B2D" />
        <ellipse cx="12" cy="12" rx="4.2" ry="6.2" fill="var(--mx-mantle, #1E1E2E)" />
      </svg>
    );
  }

  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" data-browser-brand="internal" style={{ flexShrink: 0, color: 'var(--mx-accent)' }}>
      <circle cx="12" cy="12" r="9.2" stroke="currentColor" strokeWidth="1.8" />
      <path d="M2.8 12h18.4M12 2.8a13.5 13.5 0 0 1 0 18.4M12 2.8a13.5 13.5 0 0 0 0 18.4" stroke="currentColor" strokeWidth="1.5" />
    </svg>
  );
}
