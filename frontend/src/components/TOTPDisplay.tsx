import { useState, useEffect } from 'react';
import { GenerateTOTP, ClearClipboard } from '../../wailsjs/go/main/App';

export default function TOTPDisplay({ secret, itemId }: { secret: string, itemId: string }) {
  const [code, setCode] = useState<string>('------');
  const [copied, setCopied] = useState(false);
  const [progress, setProgress] = useState(0);

  useEffect(() => {
    if (!secret) return;

    const fetchCode = async () => {
      try {
        const c = await GenerateTOTP(secret);
        setCode(c);
      } catch (err) {
        console.error("TOTP generation error:", err);
      }
    };

    fetchCode();

    const interval = setInterval(() => {
      const epoch = Math.floor(Date.now() / 1000);
      const remaining = 30 - (epoch % 30);
      setProgress((remaining / 30) * 100);
      
      // Fetch new code when remaining is exactly 30 (just rolled over)
      if (remaining === 30) {
        fetchCode();
      }
    }, 1000);

    return () => clearInterval(interval);
  }, [secret]);

  const handleCopy = async () => {
    if (code === '------') return;
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
      
      setTimeout(() => {
        ClearClipboard();
      }, 60000);
    } catch (err) {}
  };

  if (!secret) return null;

  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', marginTop: '0.5rem' }}>
      <button 
        style={{ 
          background: 'rgba(255, 255, 255, 0.05)', 
          border: '1px solid rgba(255,255,255,0.1)', 
          borderRadius: 'var(--radius-sm)',
          padding: '0.3rem 0.8rem', 
          fontSize: '1.2rem', 
          fontWeight: 600, 
          letterSpacing: '3px', 
          fontFamily: 'monospace', 
          color: 'var(--accent-color)',
          cursor: 'pointer',
          transition: 'all 0.2s'
        }}
        title="复制 2FA 验证码"
        onClick={handleCopy}
        onMouseOver={e => e.currentTarget.style.background = 'rgba(255, 255, 255, 0.1)'}
        onMouseOut={e => e.currentTarget.style.background = 'rgba(255, 255, 255, 0.05)'}
      >
        {copied ? '已复制 ✔️' : code}
      </button>
      <div style={{ width: '22px', height: '22px', borderRadius: '50%', background: `conic-gradient(var(--accent-color) ${progress}%, rgba(255,255,255,0.1) ${progress}%)` }}></div>
    </div>
  );
}
