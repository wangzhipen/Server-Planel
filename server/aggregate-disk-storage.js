'use strict';

const fs = require('fs');
const path = require('path');

/**
 * Multer disk storage with a request-wide byte ceiling.  Multer's per-file
 * limit is not enough when many files are uploaded in one request, so bytes
 * are counted while the multipart stream is being written.
 */
class AggregateDiskStorage {
  constructor({ destination, filename, maxBytes }) {
    this.destination = destination;
    this.filename = filename;
    this.maxBytes = maxBytes;
  }

  _handleFile(req, file, cb) {
    const contentLength = Number(req.headers['content-length']);
    // Multipart framing adds a small amount of overhead; reject obviously
    // oversized requests before allocating a destination file.
    if (Number.isFinite(contentLength) && contentLength > this.maxBytes + 16 * 1024 * 1024) {
      const error = new Error('单次上传总大小超过限制');
      error.code = 'LIMIT_TOTAL_SIZE';
      return cb(error);
    }

    this.destination(req, file, (destinationError, destinationDir) => {
      if (destinationError) return cb(destinationError);
      this.filename(req, file, (filenameError, filename) => {
        if (filenameError) return cb(filenameError);
        const target = path.join(destinationDir, filename);
        const output = fs.createWriteStream(target, { flags: 'wx' });
        let bytes = 0;
        let settled = false;
        const finish = (error, info) => {
          if (settled) return;
          settled = true;
          cb(error, info);
        };
        const cleanup = error => {
          if (!settled) finish(error);
          output.destroy();
          fs.unlink(target, () => {});
        };

        file.stream.on('data', chunk => {
          if (settled) return;
          bytes += chunk.length;
          req._aggregateUploadBytes = (req._aggregateUploadBytes || 0) + chunk.length;
          if (req._aggregateUploadBytes > this.maxBytes) {
            const error = new Error('单次上传总大小超过限制');
            error.code = 'LIMIT_TOTAL_SIZE';
            file.stream.destroy(error);
            cleanup(error);
          }
        });
        file.stream.on('error', cleanup);
        output.on('error', cleanup);
        output.on('finish', () => finish(null, { destination: destinationDir, filename, path: target, size: bytes }));
        file.stream.pipe(output);
      });
    });
  }

  _removeFile(_req, file, cb) {
    fs.unlink(file.path, cb);
  }
}

module.exports = AggregateDiskStorage;
