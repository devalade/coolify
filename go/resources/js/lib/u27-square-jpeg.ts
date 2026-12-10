/** The icon JPEG the browser sends: a centered square at 256 pixels, as the PHP project page makes it. */
export async function squareJpeg(file: File, name: string): Promise<File> {
    const bitmap = await createImageBitmap(file);
    const crop = Math.min(bitmap.width, bitmap.height);
    const canvas = document.createElement('canvas');
    canvas.width = 256;
    canvas.height = 256;
    const context = canvas.getContext('2d');
    if (context === null) {
        bitmap.close();
        throw new Error('The canvas is not available.');
    }
    context.fillStyle = '#ffffff';
    context.fillRect(0, 0, 256, 256);
    context.drawImage(bitmap, (bitmap.width - crop) / 2, (bitmap.height - crop) / 2, crop, crop, 0, 0, 256, 256);
    bitmap.close();

    const blob = await new Promise<Blob>((resolve, reject) => {
        canvas.toBlob(
            (value) => (value ? resolve(value) : reject(new Error('JPEG compression failed'))),
            'image/jpeg',
            0.8,
        );
    });

    return new File([blob], name, { type: 'image/jpeg' });
}
