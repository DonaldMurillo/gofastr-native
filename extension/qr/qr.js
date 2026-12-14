(() => {
  'use strict';
  const name = 'gofastr.qr/v1', svgNS = 'http://www.w3.org/2000/svg';
  const keys = ['data', 'caption', 'darkHex', 'lightHex', 'size', 'quietZone', 'correction', 'matrixSize', 'matrix'];
  const color = /^#[0-9A-F]{6}$/;
  const bytes = value => new TextEncoder().encode(value).length;
  const between = (value, min, max) => Number.isInteger(value) && value >= min && value <= max;
  // Go encodes the matrix and checks it against the data; this only checks the shape.
  const parse = snapshot => {
    const content = JSON.parse(snapshot.payload);
    if (!content || typeof content !== 'object' || Array.isArray(content) || Object.keys(content).some(key => !keys.includes(key))) {
      throw new Error('Invalid QR payload.');
    }
    const { data, caption = '', darkHex, lightHex, size, quietZone, correction, matrixSize, matrix } = content;
    if (typeof data !== 'string' || !data || bytes(data) > 2048 ||
        typeof caption !== 'string' || bytes(caption) > 256 || /\p{Cc}/u.test(caption) ||
        !color.test(darkHex) || !color.test(lightHex) || !between(size, 64, 1024) || !between(quietZone, 0, 8) ||
        !['L', 'M', 'Q', 'H'].includes(correction) || !between(matrixSize, 21, 177) || (matrixSize - 21) % 4 !== 0 ||
        typeof matrix !== 'string' || matrix.length !== matrixSize * matrixSize || /[^01]/.test(matrix)) {
      throw new Error('Invalid QR payload.');
    }
    return { caption, darkHex, lightHex, size, quietZone, matrixSize, matrix };
  };
  // One path of horizontal runs, in module units offset by the quiet zone.
  const modulePath = ({ matrixSize, matrix, quietZone }) => {
    const parts = [];
    for (let row = 0; row < matrixSize; row++) {
      let column = 0;
      while (column < matrixSize) {
        if (matrix[row * matrixSize + column] !== '1') { column++; continue; }
        const start = column;
        while (column < matrixSize && matrix[row * matrixSize + column] === '1') column++;
        parts.push('M' + (start + quietZone) + ' ' + (row + quietZone) + 'h' + (column - start) + 'v1h-' + (column - start) + 'z');
      }
    }
    return parts.join('');
  };
  const svg = (tag, attrs) => {
    const node = document.createElementNS(svgNS, tag);
    for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, String(value));
    return node;
  };

  const mount = (container, snapshot) => {
    let content = parse(snapshot);
    const figure = document.createElement('figure');
    figure.setAttribute('data-gfw-qr', '');
    figure.style.margin = '0';
    figure.style.display = 'flex';
    figure.style.flexDirection = 'column';
    figure.style.alignItems = 'center';
    figure.style.gap = '8px';
    const code = svg('svg', { role: 'img', 'aria-label': 'QR code', 'shape-rendering': 'crispEdges', 'data-gfw-qr-code': '' });
    code.style.maxWidth = '100%';
    code.style.height = 'auto';
    code.style.display = 'block';
    const background = svg('rect', { x: 0, y: 0 });
    const modules = svg('path', {});
    code.append(background, modules);
    const caption = document.createElement('figcaption');
    caption.setAttribute('data-gfw-qr-caption', '');
    caption.style.textAlign = 'center';
    figure.append(code, caption);
    const render = () => {
      const total = content.matrixSize + 2 * content.quietZone;
      // Whole CSS pixels per module when the requested size allows it.
      const side = content.size >= total ? Math.floor(content.size / total) * total : content.size;
      code.setAttribute('viewBox', '0 0 ' + total + ' ' + total);
      code.setAttribute('width', String(side));
      code.setAttribute('height', String(side));
      code.style.width = side + 'px';
      code.style.height = 'auto';
      code.style.aspectRatio = '1 / 1';
      background.setAttribute('width', String(total));
      background.setAttribute('height', String(total));
      background.setAttribute('fill', content.lightHex);
      modules.setAttribute('d', modulePath(content));
      modules.setAttribute('fill', content.darkHex);
      caption.textContent = content.caption;
      caption.hidden = !content.caption;
    };
    render();
    container.replaceChildren(figure);
    return {
      update(next) {
        content = parse(next);
        render();
      },
      dispose() {
        figure.remove();
      },
    };
  };

  (window.__gofastr_component_extension_definitions ||= []).push({
    name, capabilities: () => ({ [name]: 'available' }), mount,
  });
})();
