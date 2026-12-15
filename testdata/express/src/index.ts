import express from 'express';
import tasksRouter from './routes/tasks';
import healthRouter from './routes/health';

const app = express();
app.use(express.json());
app.use('/api/v1/tasks', tasksRouter);
app.use(healthRouter);

app.listen(4000);
