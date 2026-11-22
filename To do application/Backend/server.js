
const express = require("express");
const fs = require("fs");
const path = require("path");
const cors = require("cors");

const app = express();
const PORT = 3000;

// Middleware
app.use(cors());
app.use(express.json());

// Path of tasks.json
const tasksFile = path.join(__dirname, "tasks.json");

// Read tasks from JSON file
function readTasks() {
    try {
        const data = fs.readFileSync(tasksFile, "utf8");
        return JSON.parse(data);
    } catch (error) {
        return [];
    }
}

// Save tasks to JSON file
function saveTasks(tasks) {
    fs.writeFileSync(
        tasksFile,
        JSON.stringify(tasks, null, 2)
    );
}

// Home route
app.get("/", (req, res) => {
    res.send("My To-Do Backend is working!");
});

// GET: Fetch all tasks
app.get("/tasks", (req, res) => {
    const tasks = readTasks();
    res.json(tasks);
});

// POST: Add a new task
app.post("/tasks", (req, res) => {
    const { title, description } = req.body;

    if (!title || !title.trim()) {
        return res.status(400).json({
            message: "Task title is required"
        });
    }

    const tasks = readTasks();

    const newTask = {
        id: Date.now(),
        title: title.trim(),
        description: description || "",
        completed: false
    };

    tasks.push(newTask);
    saveTasks(tasks);

    res.status(201).json({
        message: "Task added successfully",
        task: newTask
    });
});

// PATCH: Update task completion status
app.patch("/tasks/:id", (req, res) => {
    const taskId = Number(req.params.id);
    const tasks = readTasks();

    const task = tasks.find(
        task => task.id === taskId
    );

    if (!task) {
        return res.status(404).json({
            message: "Task not found"
        });
    }

    if (typeof req.body.completed !== "boolean") {
        return res.status(400).json({
            message: "Valid completed status is required"
        });
    }

    task.completed = req.body.completed;

    saveTasks(tasks);

    res.json({
        message: "Task updated successfully",
        task: task
    });
});

// DELETE: Delete a task
app.delete("/tasks/:id", (req, res) => {
    const taskId = Number(req.params.id);
    const tasks = readTasks();

    const updatedTasks = tasks.filter(
        task => task.id !== taskId
    );

    if (tasks.length === updatedTasks.length) {
        return res.status(404).json({
            message: "Task not found"
        });
    }

    saveTasks(updatedTasks);

    res.json({
        message: "Task deleted successfully"
    });
});

// Start server
app.listen(PORT, () => {
    console.log(`Server is running on http://localhost:${PORT}`);
});
